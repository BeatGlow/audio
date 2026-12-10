package main

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMPanningPlacesAndSlidesTheSoundingVoice(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:8]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Volume: 0xc0, Effect: 8, Param: 128}
	song.Patterns[0][1][0] = xm.Cell{Volume: 0xc0}
	song.Patterns[0][2][0] = xm.Cell{Effect: 8, Param: 255}
	song.Patterns[0][3][0] = xm.Cell{Effect: 0x19, Param: 0x0f}
	song.Patterns[0][4][0] = xm.Cell{Effect: 0x19}
	song.Patterns[0][5][0] = xm.Cell{Volume: 0xd0}
	song.Patterns[0][6][0] = xm.Cell{Volume: 0xef}
	song.Patterns[0][7][0] = xm.Cell{Volume: 0xe0}
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM stopped while applying panning controls: %s", got.Terminal)
	}
	for _, check := range []struct {
		row, tick, right int
	}{
		{0, 0, 128}, {1, 0, 0}, {2, 0, 255},
		{3, 0, 255}, {3, 4, 195}, {4, 4, 135},
		{5, 0, 135}, {5, 1, 0}, {6, 4, 60}, {7, 4, 60},
	} {
		start := (check.row*song.Speed + check.tick) * 960
		var power [2]float64
		for frame := start; frame < start+960; frame++ {
			for ch := range power {
				x := float64(got.Samples[frame*2+ch])
				power[ch] += x * x
			}
		}
		if total := power[0] + power[1]; total < 0.1 ||
			math.Abs(power[1]/total-float64(check.right)/256) > 1e-6 {
			t.Errorf("row %d tick %d: stereo power %v, expected right fraction %d/256", check.row, check.tick, power, check.right)
		}
	}
}
