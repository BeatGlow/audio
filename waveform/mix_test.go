package waveform_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestFloatWaveformKeepsTheOtherChannelWhenOneIsNonfinite(t *testing.T) {
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		data := alacTestWAV([][]int32{
			{int32(math.Float32bits(bad))},
			{int32(math.Float32bits(0.5))},
		}, 32)
		binary.LittleEndian.PutUint16(data[20:22], 3) // WAVE IEEE float.
		peaks, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
		if err != nil {
			t.Fatal(err)
		}
		var right float32
		for _, peak := range peaks {
			right = max(right, peak[1])
		}
		if right != 0.5 {
			t.Errorf("left input %v: right peak = %v, want 0.5", bad, right)
		}
	}
}
