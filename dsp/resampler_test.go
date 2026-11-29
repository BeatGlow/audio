package dsp_test

import (
	"testing"

	"github.com/BeatGlow/audio/dsp"
)

func TestPlanarResamplerRejectsMalformedBuffersThenContinues(t *testing.T) {
	r, err := dsp.NewPlanarResampler(8_000, 16_000, 3600, 2)
	if err != nil {
		t.Fatal(err)
	}
	src := [][]float64{{1}, {2}}
	dst := [][]float64{{0}, {0}}
	for _, inputs := range []struct {
		dst, src [][]float64
	}{
		{
			dst[:1],
			src,
		},
		{
			dst,
			src[:1],
		},
		{
			[][]float64{{0, 0}, {0}},
			src,
		},
		{
			dst,
			[][]float64{{1, 2}, {3}},
		},
	} {
		if out, in, err := r.Process(inputs.dst, inputs.src); err == nil || out != 0 || in != 0 {
			t.Fatalf("malformed buffer produced %d frames from %d with %v", out, in, err)
		}
	}
	if out, in, err := r.Process(dst, src); err != nil || out != 1 || in != 1 {
		t.Fatalf("valid buffer produced %d frames from %d with %v", out, in, err)
	}
	if out, in, err := r.Process(dst, nil); err != nil || out != 1 || in != 0 {
		t.Fatalf("draining last input produced %d frames from %d with %v", out, in, err)
	}
	if out, in, err := r.Process(dst, nil); err != nil || out != 0 || in != 0 {
		t.Fatalf("draining exhausted filter produced %d frames from %d with %v", out, in, err)
	}
}
