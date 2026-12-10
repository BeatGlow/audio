package main

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMGlobalVolumeChangesTheWholeMix(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:5]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][1] = xm.Cell{Note: 49, Instrument: 1, Effect: 8, Param: 0}
	song.Patterns[0][0][2] = xm.Cell{Note: 49, Instrument: 1, Effect: 8, Param: 255}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x10, Param: 32}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x11, Param: 0x08}
	song.Patterns[0][3][0] = xm.Cell{Effect: 0x11}
	song.Patterns[0][4][0] = xm.Cell{Effect: 0x10, Param: 64}
	reference := cloneXMGlobalControlsForFullVolume(song)
	a, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := render(reference, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.Terminal != "EOF" || a.Frames != b.Frames {
		t.Fatalf("global volume replay did not finish: %s after %d frames", a.Terminal, a.Frames)
	}
	for _, at := range []struct{ row, tick, volume int }{
		{1, 0, 32}, {2, 0, 32}, {2, 1, 24}, {2, 3, 8}, {2, 4, 0}, {3, 4, 0}, {4, 0, 64},
	} {
		start := (at.row*song.Speed + at.tick) * 960 * 2
		for i := start; i < start+1920; i++ {
			want := float64(b.Samples[i]) * float64(at.volume) / 64
			if math.Abs(float64(a.Samples[i])-want) > 1e-6 {
				t.Errorf("row %d tick %d: sample %g, want %g", at.row, at.tick, a.Samples[i], want)
				break
			}
		}
	}
}

func cloneXMGlobalControlsForFullVolume(song *xm.Module) *xm.Module {
	reference := *song
	rows := make(xm.Pattern, len(song.Patterns[0]))
	for i, row := range song.Patterns[0] {
		rows[i] = append([]xm.Cell(nil), row...)
		rows[i][0] = xm.Cell{}
	}
	reference.Patterns = []xm.Pattern{rows}
	return &reference
}
