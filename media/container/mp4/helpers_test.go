package mp4_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/media/codec/aac"
	_ "github.com/BeatGlow/audio/media/codec/alac"
	_ "github.com/BeatGlow/audio/media/codec/opus"
	"github.com/BeatGlow/audio/media/container/mp4"
	"github.com/BeatGlow/audio/tag"
)

var _ = mp4.Container{}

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

// fixture reads a file of the testdata directory at the module root.
func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fixtureNames lists the MP4 files of the testdata directory.
var fixtureNames = []string{
	"aac-48000-fragmented.m4a",
	"aac-48000-progressive.m4a",
	"aac-lc-51.m4a",
	"aac-lc-stereo-44100.m4a",
	"alac-left-44100.m4a",
	"alac-multi-packet.m4a",
	"mp4-aac-he-v1-downsampled.m4a",
	"mp4-aac-he-v1-stereo.m4a",
	"mp4-aac-he-v2-edited.m4a",
	"mp4-aac-he-v2-fragmented.mp4",
	"opus-fragmented.mp4",
	"opus-progressive.mp4",
}

// rng is a small deterministic generator.
type rng uint64

func (r *rng) next() uint64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return uint64(*r >> 11)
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

func slice[T audio.Sample](b audio.Buffer[T], from, to int) audio.Buffer[T] {
	to = min(to, b.Frames())
	from = min(from, to)
	out := make(audio.Buffer[T], len(b))
	for ch := range b {
		out[ch] = b[ch][from:to]
	}
	return out
}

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
