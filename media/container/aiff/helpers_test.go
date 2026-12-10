package aiff_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/g711"
	_ "github.com/BeatGlow/audio/media/codec/ima4"
	_ "github.com/BeatGlow/audio/media/codec/pcm"
	"github.com/BeatGlow/audio/media/container/aiff"
	"github.com/BeatGlow/audio/tag"
)

var (
	_ = aiff.Container{}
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

// signal fills planes with valid samples for the format.
func signal[T audio.Sample](f audio.Format, frames int) audio.Buffer[T] {
	r := rng(uint64(frames)*7 + uint64(len(f.Layout)))
	buf := make(audio.Buffer[T], len(f.Layout))
	bits := f.Encoding.Bits
	for ch := range buf {
		buf[ch] = make([]T, frames)
		phase := 0.0
		for i := range buf[ch] {
			phase += 0.01 * float64(ch+1)
			switch p := any(&buf[ch][i]).(type) {
			case *int32:
				span := int64(1) << (bits - 1)
				v := int64(float64(span-1)*0.6*sinApprox(phase)) + int64(r.next()%64) - 32
				*p = int32(min(max(v, -span), span-1))
			case *float32:
				*p = float32(int32(r.next()>>40)-(1<<23)) / (1 << 23)
			case *float64:
				*p = float64(int64(r.next()>>20)-(1<<42)) / (1 << 42)
			}
		}
	}
	return buf
}

func sinApprox(x float64) float64 {
	// Triangle wave in [-1, 1]; exactness does not matter.
	x /= 6.283185307179586
	x -= float64(int64(x))
	if x < 0.5 {
		return 4*x - 1
	}
	return 3 - 4*x
}

// newEncode writes through media.NewWriter.
func newEncode[T audio.Sample](ctx context.Context, w io.Writer, c media.MuxContainer, codec media.CodecID,
	f audio.Format, in audio.Buffer[T], o ...media.WriterOption) error {
	found, ok := media.LookupCodec(codec)
	if !ok {
		return fmt.Errorf("codec %s not registered", codec)
	}
	enc, ok := found.(media.EncodeCodec)
	if !ok {
		return fmt.Errorf("codec %s cannot encode", codec)
	}
	wr, err := media.NewWriter[T](ctx, w, c, enc, f, o...)
	if err != nil {
		return err
	}
	if err := writeBatches[T](wr, in, 777); err != nil {
		return errors.Join(err, wr.Abort())
	}
	return wr.Close()
}

// drain reads a source to EOF in chunks.
func drain[T audio.Sample](t testing.TB, src audio.Source[T], chunk int) audio.Buffer[T] {
	t.Helper()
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
			return out
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if n == 0 {
			t.Fatal("read made no progress")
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

// readSome reads up to n frames after a seek.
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

// chunk finds a top-level chunk of an AIFF file and returns its header offset.
func chunk(t testing.TB, file []byte, id string) (at, size int) {
	t.Helper()
	for pos := 12; pos+8 <= len(file); {
		n := int(binary.BigEndian.Uint32(file[pos+4:]))
		if string(file[pos:pos+4]) == id {
			return pos, n
		}
		pos += 8 + n + n%2
	}
	t.Fatalf("no %s chunk", id)
	return 0, 0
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
