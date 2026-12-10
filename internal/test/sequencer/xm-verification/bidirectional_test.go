package main

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMBidirectionalLoopReflectsAtTheExclusiveEnd(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:1]
	clear(song.Patterns[0][0])
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	sample := &song.Instruments[0].Samples[0]
	sample.Length, sample.LoopStart, sample.LoopLength = 4, 0, 4
	sample.Type, sample.Pan, sample.Volume, sample.FineTune = 2, 0, 64, 0
	sample.PCM = audio.Buffer[float64]{{0, .25, .50, .75}}
	out, err := render(song, 8363, 113, 12, true)
	if err != nil {
		t.Fatal(err)
	}
	var left []float32
	for i := 0; i < len(out.Samples); i += 2 {
		left = append(left, out.Samples[i])
	}
	want := []float32{0, .125, .25, .375, .375, .375, .25, .125, 0, .125, .25, .375}
	if !slices.Equal(left, want) {
		t.Fatalf("left PCM at bidirectional boundaries = %v, want %v", left, want)
	}
}
