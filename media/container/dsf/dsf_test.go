package dsf_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/dsd"
	"github.com/BeatGlow/audio/media/container/dsf"
)

type memFile struct {
	buf []byte
	pos int64
}

func (m *memFile) Write(p []byte) (int, error) {
	if end := m.pos + int64(len(p)); end > int64(len(m.buf)) {
		m.buf = append(m.buf, make([]byte, end-int64(len(m.buf)))...)
	}
	copy(m.buf[m.pos:], p)
	m.pos += int64(len(p))
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += m.pos
	case io.SeekEnd:
		off += int64(len(m.buf))
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	m.pos = off
	return off, nil
}

// plainWriter hides Seek.
type plainWriter struct{ w io.Writer }

func (p plainWriter) Write(b []byte) (int, error) { return p.w.Write(b) }

func signal(channels, frames int) audio.Buffer[int32] {
	b := make(audio.Buffer[int32], channels)
	for ch := range b {
		b[ch] = make([]int32, frames)
		for i := range b[ch] {
			b[ch][i] = int32(float64(1<<22) * math.Sin(float64(i)*0.05*float64(ch+1)))
		}
	}
	return b
}

var layouts = map[int]audio.Layout{
	1: audio.MonoLayout, 2: audio.StereoLayout, 6: audio.Surround51Layout,
}

func pcmFormat(rate, channels int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layouts[channels], Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
}

func writeNew(t testing.TB, mult int, f audio.Format, pcm audio.Buffer[int32], w io.Writer, declared bool) {
	t.Helper()
	var opts []media.WriterOption
	if declared {
		opts = append(opts, media.WithFrameCount(int64(pcm.Frames())))
	}
	wr, err := media.NewWriter[int32](context.Background(), w, dsf.Container{}, dsd.Codec{Multiple: mult}, f, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wr.WriteFrames(pcm); err != nil {
		t.Fatal(err)
	}
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWriterNeedsSeekOrCount(t *testing.T) {
	f := pcmFormat(44100, 2)
	_, err := media.NewWriter[int32](context.Background(), plainWriter{io.Discard}, dsf.Container{}, dsd.Codec{Multiple: 64}, f)
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("err = %v", err)
	}
}

// TestHeaderMatchesFileLength checks the sizes the header declares against
// the real file, with and without a declared count.
func TestHeaderMatchesFileLength(t *testing.T) {
	for _, declared := range []bool{true, false} {
		for _, frames := range []int{0, 1, 3000, 5000} {
			t.Run(fmt.Sprint(declared, frames), func(t *testing.T) {
				var out memFile
				f := pcmFormat(44100, 2)
				writeNew(t, 64, f, signal(2, frames), &out, declared)
				data := out.buf
				le := binary.LittleEndian
				if string(data[:4]) != "DSD " || string(data[80:84]) != "data" {
					t.Fatalf("header damaged: % x", data[:92])
				}
				if got := le.Uint64(data[12:]); got != uint64(len(data)) {
					t.Fatalf("file size field %d, file %d", got, len(data))
				}
				if got := le.Uint64(data[84:]); got != uint64(len(data)-80) {
					t.Fatalf("data chunk size %d, want %d", got, len(data)-80)
				}
				if got := le.Uint64(data[64:]); got != uint64(frames*64) {
					t.Fatalf("sample count %d, want %d", got, frames*64)
				}
			})
		}
	}
}
