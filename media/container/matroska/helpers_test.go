package matroska_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/aac"
	_ "github.com/BeatGlow/audio/media/codec/ac3"
	_ "github.com/BeatGlow/audio/media/codec/dts"
	_ "github.com/BeatGlow/audio/media/codec/flac"
	_ "github.com/BeatGlow/audio/media/codec/mp3"
	_ "github.com/BeatGlow/audio/media/codec/opus"
	_ "github.com/BeatGlow/audio/media/codec/pcm"
	_ "github.com/BeatGlow/audio/media/codec/truehd"
	_ "github.com/BeatGlow/audio/media/codec/vorbis"
	_ "github.com/BeatGlow/audio/media/container/matroska"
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

// fixtures lists the Matroska and WebM files of the repository.
func fixtures(t testing.TB) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{"*.mka", "*.webm", "*.mkv"} {
		m, err := filepath.Glob(filepath.Join("..", "..", "..", "testdata", pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	return files
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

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

func newReader[T audio.Sample](t testing.TB, b []byte, o ...media.ReaderOption) media.Reader[T] {
	t.Helper()
	r, err := media.NewReader[T](context.Background(), bytes.NewReader(b), o...)
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}
