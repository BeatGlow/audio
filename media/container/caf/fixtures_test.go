package caf_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// readAll decodes a file to the native sample type of the fixture.
func readAll(t *testing.T, fx fixture, data []byte) (audio.Format, string, int) {
	t.Helper()
	switch {
	case strings.HasPrefix(fx.pack, "f32"):
		r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		pcm := drainPlanes(t, r, 1000)
		return r.PCMFormat(), packPCM(pcm, fx.pack), pcm.Frames()
	case strings.HasPrefix(fx.pack, "f64"):
		r, err := media.NewReader[float64](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		pcm := drainPlanes(t, r, 1000)
		return r.PCMFormat(), packPCM(pcm, fx.pack), pcm.Frames()
	}
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	pcm := drainPlanes(t, r, 1000)
	return r.PCMFormat(), packPCM(pcm, fx.pack), pcm.Frames()
}

func TestFixtures(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.file, func(t *testing.T) {
			data := readFixture(t, fx.file)
			info, err := media.Probe(t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if info.Container != "caf" || len(info.Streams) != 1 {
				t.Fatalf("container %q with %d streams", info.Container, len(info.Streams))
			}
			if s := info.Streams[0]; s.Codec != fx.codec || s.Frames != int64(fx.frames) || s.Format.RateHz != fx.rate || len(s.Format.Layout) != fx.channels {
				t.Errorf("stream = %+v, want %s, %d frames, %d Hz, %d channels", s, fx.codec, fx.frames, fx.rate, fx.channels)
			}
			format, hash, frames := readAll(t, fx, data)
			if frames != fx.frames {
				t.Errorf("decoded %d frames, want %d", frames, fx.frames)
			}
			if format.RateHz != fx.rate || len(format.Layout) != fx.channels {
				t.Errorf("format %+v", format)
			}
			if hash != fx.hash {
				t.Errorf("PCM hash %s, want %s", hash, fx.hash)
			}
		})
	}
}
