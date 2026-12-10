package loudness_test

import (
	"context"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
)

type seekableCtxSource struct {
	pcmSource[float32]
	seeked   int64
	ctxReads int
}

func (s *seekableCtxSource) SeekFrame(n int64) error { s.seeked = n; return nil }
func (s *seekableCtxSource) ReadFramesContext(ctx context.Context, dst audio.Buffer[float32]) (int, error) {
	s.ctxReads++
	return s.ReadFrames(dst)
}

// Normalizing must not take away what the source can do: a seekable,
// context-aware source stays seekable and context-aware, and its gain is
// still applied on the context path. Otherwise player seeking and cancellation
// stop working once normalization is on.
func TestNormalizeKeepsSeekAndContextReads(t *testing.T) {
	src := &seekableCtxSource{pcmSource: pcmSource[float32]{
		format: floatFormat(48000, 32, audio.StereoLayout),
		planes: audio.Buffer[float32]{{0.1, 0.1}, {0.2, 0.2}},
		chunk:  2,
	}}
	ref := loudness.Measurement{IntegratedLUFS: -26, TruePeakDBTP: -30, HasIntegrated: true}
	out, err := loudness.Normalize[float32](src, ref, loudness.Target{LUFS: -20, PeakCeilingDBTP: -1})
	if err != nil {
		t.Fatal(err)
	}
	seeker, ok := out.(audio.FrameSeeker)
	if !ok {
		t.Fatal("normalized source lost FrameSeeker")
	}
	if err := seeker.SeekFrame(42); err != nil || src.seeked != 42 {
		t.Fatalf("SeekFrame forwarded %d, %v", src.seeked, err)
	}
	cs, ok := out.(audio.ContextSource[float32])
	if !ok {
		t.Fatal("normalized source lost ReadFramesContext")
	}
	dst := audio.Buffer[float32]{make([]float32, 2), make([]float32, 2)}
	if _, err := cs.ReadFramesContext(context.Background(), dst); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	want := float32(0.1 * math.Pow(10, 6.0/20))
	if src.ctxReads != 1 || math.Abs(float64(dst[0][0]-want)) > 1e-6 {
		t.Fatalf("ctxReads %d, sample %v, want %v", src.ctxReads, dst[0][0], want)
	}
	if _, err := cs.ReadFramesContext(nil, dst); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: err = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cs.ReadFramesContext(canceled, dst); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: err = %v", err)
	}
	if got := out.PCMFormat().RateHz; got != 48000 {
		t.Errorf("PCMFormat rate = %d", got)
	}
	if _, err := out.ReadFrames(audio.Buffer[float32]{make([]float32, 2)}); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong channel count: err = %v", err)
	}
}

// A nil source and a unity gain are the edge cases callers hit: nil is an
// error, and nothing to change returns the source untouched.
func TestNormalizeNilSourceAndUnityGain(t *testing.T) {
	ref := loudness.Measurement{IntegratedLUFS: -20, TruePeakDBTP: -10, HasIntegrated: true}
	target := loudness.Target{LUFS: -20, PeakCeilingDBTP: -1}
	if _, err := loudness.Normalize[float32](nil, ref, target); err == nil {
		t.Error("nil source accepted")
	}
	src := &pcmSource[float32]{format: floatFormat(48000, 32, audio.StereoLayout)}
	out, err := loudness.Normalize[float32](src, ref, target)
	if err != nil || out != audio.Source[float32](src) {
		t.Errorf("unity gain returned %v, %v; want the original source", out, err)
	}
	if _, err := loudness.Normalize[float32](src, ref, loudness.Target{LUFS: -20, PeakCeilingDBTP: 3}); err == nil {
		t.Error("ceiling above 0 dBTP accepted")
	}
}
