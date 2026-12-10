package asf_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/wma"
	_ "github.com/BeatGlow/audio/media/container/asf"
	"github.com/BeatGlow/audio/tag"
)

const fixtureDir = "../../../testdata/"

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func fixtureNames(t testing.TB) []string {
	t.Helper()
	files, err := filepath.Glob(fixtureDir + "wma-*.wma")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".wma"))
	}
	return names
}

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(fixtureDir + name + ".wma")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type source[T audio.Sample] interface {
	audio.Source[T]
	Close() error
	Metadata() tag.Metadata
	PCMFormat() audio.Format
}

func openNew[T audio.Sample](t testing.TB, r io.Reader) (source[T], error) {
	d, err := media.NewReader[T](t.Context(), r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

type result[T audio.Sample] struct {
	format audio.Format
	count  int64
	known  bool
	seek   bool
	meta   tag.Metadata
	pcm    [][]T
	end    error
}

func drain[T audio.Sample](src audio.Source[T], channels, chunk int) ([][]T, error) {
	out := make([][]T, channels)
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, chunk)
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
	r := result[T]{format: src.PCMFormat(), meta: src.Metadata()}
	if c, ok := src.(audio.FrameCounter); ok {
		r.count, r.known = c.FrameCount()
	}
	_, r.seek = src.(audio.FrameSeeker)
	r.pcm, r.end = drain[T](src, len(r.format.Layout), 777)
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

// class names the error classes of the golden records.
func class(err error) string {
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, media.ErrSeekRequired):
		return "seek-required"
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

func input(data []byte) media.Input {
	return media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
}

// probeSource returns the codec and sample rate of the first stream.
func probeSource(t testing.TB, r io.Reader) (media.CodecID, int) {
	t.Helper()
	info, err := media.Probe(t.Context(), r)
	if err != nil || len(info.Streams) == 0 {
		return "", 0
	}
	return info.Streams[0].Codec, info.Streams[0].Format.RateHz
}
