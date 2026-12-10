package waveform_test

import (
	"bytes"
	"testing"

	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormKeepsALACAndMatroskaChannelsDistinct(t *testing.T) {
	for _, test := range []struct {
		name      string
		fixture   string
		leftPeak  float32
		rightPeak float32
	}{
		{
			"Apple Lossless stereo",
			"alac-left-44100.m4a",
			0.5,
			0,
		},
		{
			"Matroska 5.1 with rear-right signal",
			"matroska-pcm-back-right.mka",
			0,
			0.35355338,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := bytes.NewReader(readMediaFixture(t, test.fixture))
			peaks, err := waveform.File(t.Context(), reader, reader.Size(), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != waveform.DefaultPoints {
				t.Fatalf("got %d points, want %d", len(peaks), waveform.DefaultPoints)
			}
			var left, right float32
			for _, pair := range peaks {
				left, right = max(left, pair[0]), max(right, pair[1])
			}
			if left != test.leftPeak || right != test.rightPeak {
				t.Fatalf("left and right peaks = %g, %g, want %g, %g", left, right, test.leftPeak, test.rightPeak)
			}
		})
	}
}
