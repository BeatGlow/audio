package flac_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/flac"
	"github.com/BeatGlow/audio/media/container/flac"
	"github.com/BeatGlow/audio/tag"
)

var (
	_ = flac.Container{}
)

// memFile is an in-memory io.WriteSeeker.
type memFile struct {
	buf []byte
	pos int64
}

func (f *memFile) Write(p []byte) (int, error) {
	if end := int(f.pos) + len(p); end > len(f.buf) {
		f.buf = append(f.buf, make([]byte, end-len(f.buf))...)
	}
	copy(f.buf[f.pos:], p)
	f.pos += int64(len(p))
	return len(p), nil
}

func (f *memFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += int64(len(f.buf))
	}
	if offset < 0 {
		return 0, errors.New("negative seek")
	}
	f.pos = offset
	return offset, nil
}

// rng is a small deterministic generator.
type rng uint64

func (r *rng) next() uint64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return uint64(*r >> 11)
}

func signedFormat(rate int, layout audio.Layout, bits int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}}
}

// signal fills planes with a slow wave and a little noise, so that the
// encoder picks every subframe type. Every few thousand samples it falls
// silent, which gives constant subframes.
func signal(f audio.Format, frames int) audio.Buffer[int32] {
	r := rng(uint64(frames)*7 + uint64(len(f.Layout)))
	buf := make(audio.Buffer[int32], len(f.Layout))
	span := int64(1) << (f.Encoding.Bits - 1)
	for ch := range buf {
		buf[ch] = make([]int32, frames)
		phase := 0.0
		for i := range buf[ch] {
			phase += 0.01 * float64(ch+1)
			v := int64(0)
			switch {
			case i%9000 >= 8000:
				// Silence.
			case i%9000 >= 7000:
				v = int64(r.next()) % span // White noise.
			default:
				v = int64(float64(span-1)*0.6*triangle(phase)) + int64(r.next()%64) - 32
			}
			buf[ch][i] = int32(min(max(v, -span), span-1))
		}
	}
	return buf
}

func triangle(x float64) float64 {
	x /= 6.283185307179586
	x -= float64(int64(x))
	if x < 0.5 {
		return 4*x - 1
	}
	return 3 - 4*x
}

// newEncode writes through media.NewWriter.
func newEncode(ctx context.Context, w io.Writer, f audio.Format, in audio.Buffer[int32], o ...media.WriterOption) error {
	found, ok := media.LookupCodec(flac.CodecFLAC)
	if !ok {
		return errors.New("flac codec not registered")
	}
	wr, err := media.NewWriter[int32](ctx, w, flac.Container{}, found.(media.EncodeCodec), f, o...)
	if err != nil {
		return err
	}
	if err := writeBatches[int32](wr, in, 777); err != nil {
		return errors.Join(err, wr.Abort())
	}
	return wr.Close()
}

// writeBatches writes in batches and retries the unwritten suffix after a
// short write, as the sink contract says.
func writeBatches[T audio.Sample](w interface {
	WriteFrames(audio.Buffer[T]) (int, error)
}, in audio.Buffer[T], batch int) error {
	for done := 0; done < in.Frames(); {
		end := min(done+batch, in.Frames())
		part := make(audio.Buffer[T], len(in))
		for ch := range in {
			part[ch] = in[ch][done:end]
		}
		for part.Frames() > 0 {
			n, err := w.WriteFrames(part)
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrNoProgress
			}
			for ch := range part {
				part[ch] = part[ch][n:]
			}
		}
		done = end
	}
	return nil
}

// drain reads a source to EOF in chunks.
func drain[T audio.Sample](t testing.TB, src audio.Source[T], chunk int) audio.Buffer[T] {
	t.Helper()
	out, err := drainErr(src, chunk)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return out
}

// drainErr reads until the first error and returns the frames before it. A
// clean end gives a nil error.
func drainErr[T audio.Sample](src audio.Source[T], chunk int) (audio.Buffer[T], error) {
	out := make(audio.Buffer[T], len(src.PCMFormat().Layout))
	dst := make(audio.Buffer[T], len(out))
	for ch := range dst {
		dst[ch] = make([]T, chunk)
	}
	for {
		n, err := src.ReadFrames(dst)
		for ch := range out {
			out[ch] = append(out[ch], dst[ch][:n]...)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if n == 0 {
			return out, io.ErrNoProgress
		}
	}
}

func equalBuffers[T audio.Sample](a, b audio.Buffer[T]) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if !slices.Equal(a[ch], b[ch]) {
			return false
		}
	}
	return true
}

// slice returns frames [from, to) of a buffer.
func slice[T audio.Sample](b audio.Buffer[T], from, to int) audio.Buffer[T] {
	to = min(to, b.Frames())
	from = min(from, to)
	out := make(audio.Buffer[T], len(b))
	for ch := range b {
		out[ch] = b[ch][from:to]
	}
	return out
}

// readSome reads up to n frames after a seek, in one call.
func readSome[T audio.Sample](src audio.Source[T], n int) (audio.Buffer[T], error) {
	dst := make(audio.Buffer[T], len(src.PCMFormat().Layout))
	for ch := range dst {
		dst[ch] = make([]T, n)
	}
	got, err := src.ReadFrames(dst)
	for ch := range dst {
		dst[ch] = dst[ch][:got]
	}
	return dst, err
}

func sameMetadata(t testing.TB, got, want tag.Metadata) {
	t.Helper()
	if !reflect.DeepEqual(got.SourceTags(), want.SourceTags()) {
		t.Errorf("source tags = %+v, want %+v", got.SourceTags(), want.SourceTags())
	}
	ga, wa := got.Artwork(), want.Artwork()
	if len(ga) != len(wa) {
		t.Errorf("%d pictures, want %d", len(ga), len(wa))
		return
	}
	for i := range ga {
		if ga[i].MIMEType != wa[i].MIMEType || ga[i].Role != wa[i].Role ||
			ga[i].Description != wa[i].Description || ga[i].Size != wa[i].Size {
			t.Errorf("picture %d = %+v, want %+v", i, ga[i], wa[i])
			continue
		}
		if !bytes.Equal(pictureBytes(t, ga[i]), pictureBytes(t, wa[i])) {
			t.Errorf("picture %d data differs", i)
		}
	}
}

func pictureBytes(t testing.TB, a tag.Artwork) []byte {
	t.Helper()
	r, err := a.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return b
}

// testMetadata has text and artwork for the comment and picture blocks.
func testMetadata() tag.Metadata {
	cover := []byte("\x89PNG not really an image")
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "Cover", int64(len(cover)),
		func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(cover)), nil })
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"One", "Two"}},
	}, []tag.Artwork{art})
}

// forwardOnly hides every capability of a reader but Read.
func forwardOnly(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} }

func describe(f audio.Format) string {
	return fmt.Sprintf("%dch@%d/%d", len(f.Layout), f.RateHz, f.Encoding.Bits)
}
