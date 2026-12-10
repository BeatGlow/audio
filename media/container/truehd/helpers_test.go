package truehd_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/truehd"
	"github.com/BeatGlow/audio/media/container/matroska"
	_ "github.com/BeatGlow/audio/media/container/truehd"
)

const dataDir = "../../../internal/truehd/testdata/"

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

type fixture struct {
	name     string
	data     []byte
	channels int
	rate     int
	golden   bool // The golden records hold this fixture.
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustBytes(t testing.TB, name string) []byte { return readFile(t, dataDir+name) }

// matroskaStream joins the access units of the Matroska file's TrueHD track
// into a standalone stream.
func matroskaStream(t testing.TB) []byte {
	t.Helper()
	data := readFile(t, "../../../testdata/matroska-truehd-51.mka")
	d, err := matroska.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("matroska-truehd-51.mka: %v", err)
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

// timestamp is a 16-byte timestamp header.
func timestamp() []byte {
	h := make([]byte, 16)
	binary.BigEndian.PutUint16(h, truehd.TimestampSync)
	copy(h[2:], "timestamp-bytes")
	return h
}

func fixtures(t testing.TB) []fixture {
	t.Helper()
	var out []fixture
	for _, f := range []struct {
		name     string
		channels int
		rate     int
	}{
		{"48000-2.1.thd", 3, 48000}, {"48000-3.0.thd", 3, 48000}, {"48000-3.1.thd", 4, 48000},
		{"48000-4.0.thd", 4, 48000}, {"48000-4.1.thd", 5, 48000}, {"48000-5.0-side.thd", 5, 48000},
		{"48000-51.thd", 6, 48000}, {"48000-71.thd", 8, 48000}, {"48000-71-objects.thd", 8, 48000},
		{"96000-stereo.thd", 2, 96000},
	} {
		out = append(out, fixture{f.name, mustBytes(t, f.name), f.channels, f.rate, true})
	}
	out = append(out, fixture{"matroska-truehd-51.mka", matroskaStream(t), 6, 48000, false})
	// Every fixture again behind a timestamp header.
	for _, f := range out[:len(out):len(out)] {
		out = append(out, fixture{"timestamp-" + f.name, append(timestamp(), f.data...), f.channels, f.rate, false})
	}
	return out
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

// outcome is what a source did with one input.
type outcome[T audio.Sample] struct {
	openErr error
	result[T]
}

func run[T audio.Sample](t testing.TB, data []byte, forwardOnly bool) outcome[T] {
	t.Helper()
	var r io.Reader = bytes.NewReader(data)
	if forwardOnly {
		r = onlyReader{r}
	}
	src, err := openNew[T](t, r)
	if err != nil {
		return outcome[T]{openErr: err}
	}
	defer func() { _ = src.Close() }()
	return outcome[T]{result: inspect(src)}
}

// units splits a stream, behind its timestamp header if any, into access
// units.
func units(t testing.TB, data []byte) [][]byte {
	t.Helper()
	offset, ok := truehd.StreamOffset(data[:min(len(data), truehd.StreamPrefixSize)])
	if !ok {
		t.Fatal("no stream start")
	}
	data = data[offset:]
	var out [][]byte
	for len(data) != 0 {
		size, err := truehd.AccessUnitSize(data)
		if err != nil || size > len(data) {
			t.Fatalf("bad access unit at %d bytes from the end", len(data))
		}
		out = append(out, data[:size])
		data = data[size:]
	}
	return out
}
