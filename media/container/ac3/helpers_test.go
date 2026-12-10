package ac3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/ac3"
	_ "github.com/BeatGlow/audio/media/container/ac3"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

type fixture struct {
	name     string
	data     []byte
	codec    media.CodecID
	packets  int // Packets the demuxer should find.
	channels int
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// matroskaStream joins the packets of a Matroska file's AC-3 or E-AC-3
// track into a standalone stream.
func matroskaStream(t testing.TB, name string) []byte {
	t.Helper()
	data := readFile(t, "../../../testdata/"+name)
	d, err := matroska.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = d.Close() }()
	var out []byte
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p.Data...)
	}
}

func fixtures(t testing.TB) []fixture {
	t.Helper()
	dir := "../../../internal/dolby/testdata/"
	return []fixture{
		{"tones-4.0.ac3", readFile(t, dir+"tones-4.0.ac3"), "ac3", 2, 4},
		{"tones-5.1.ac3", readFile(t, dir+"tones-5.1.ac3"), "ac3", 2, 6},
		{"tone-mono.eac3", readFile(t, dir+"tone-mono.eac3"), "eac3", 2, 1},
		{"tones-7.1-additive.eac3", readFile(t, dir+"tones-7.1-additive.eac3"), "eac3", 3, 8},
		{"tones-7.1-replacement.eac3", readFile(t, dir+"tones-7.1-replacement.eac3"), "eac3", 3, 8},
		{"matroska-ac3.mka", matroskaStream(t, "matroska-ac3.mka"), "ac3", 0, 2},
		{"matroska-eac3.mka", matroskaStream(t, "matroska-eac3.mka"), "eac3", 0, 6},
		{"matroska-eac3-71.mka", matroskaStream(t, "matroska-eac3-71.mka"), "eac3", 3, 8},
	}
}

type source[T audio.Sample] interface {
	audio.Source[T]
	Close() error
}

type result[T audio.Sample] struct {
	format   audio.Format
	count    int64
	known    bool
	seekable bool
	pcm      [][]T
	end      error
}

func drain[T audio.Sample](src source[T], channels int) ([][]T, error) {
	out := make([][]T, channels)
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, 777)
	}
	for {
		n, err := src.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err != nil {
			return out, err
		}
	}
}

func inspect[T audio.Sample](src source[T]) result[T] {
	r := result[T]{format: src.PCMFormat()}
	if c, ok := src.(audio.FrameCounter); ok {
		r.count, r.known = c.FrameCount()
	}
	_, r.seekable = src.(audio.FrameSeeker)
	r.pcm, r.end = drain(src, len(r.format.Layout))
	return r
}

func sameBlocks[T audio.Sample](a, b [][]T) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float64bits(float64(a[ch][i])) != math.Float64bits(float64(b[ch][i])) {
				return false
			}
		}
	}
	return true
}

// class names the error classes the golden records use.
func class(err error) string {
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, media.ErrUnsupported):
		return "unsupported-format"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected-eof"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, io.ErrClosedPipe):
		return "closed-pipe"
	case errors.Is(err, media.ErrPacketLimit):
		return "packet-limit"
	case errors.Is(err, media.ErrTrackSelectionUnsupported):
		return "track-selection-unsupported"
	}
	return "other"
}

func openNew[T audio.Sample](t testing.TB, r io.Reader) (source[T], error) {
	d, err := media.NewReader[T](t.Context(), r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// syncframes splits a stream into its syncframes.
func syncframes(t testing.TB, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) != 0 {
		size, err := dolby.SyncframeSize(data)
		if err != nil || size > len(data) {
			t.Fatalf("bad syncframe at %d bytes from the end", len(data))
		}
		out = append(out, data[:size])
		data = data[size:]
	}
	return out
}

func mustBytes(t testing.TB, name string) []byte {
	t.Helper()
	return readFile(t, "../../../internal/dolby/testdata/"+name)
}
