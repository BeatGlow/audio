package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMVibratoModulatesTheHeldNoteAndRestoresItsPitch(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:4]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Effect: 0x0e, Param: 0x42}
	song.Patterns[0][1][0] = xm.Cell{Effect: 4, Param: 0x41}
	song.Patterns[0][2][0] = xm.Cell{Volume: 0xb2, Effect: 4}
	got, err := render(song, 48000, 113, 48000, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM stopped while playing vibrato: %s", got.Terminal)
	}
	base := got.State[0].Period
	for _, check := range []struct{ row, tick, delta int }{
		{1, 0, 0}, {1, 1, 7}, {1, 4, 7},
		{2, 0, 7}, {2, 1, 15}, {2, 3, -15}, {2, 4, -15},
		{3, 0, 0}, {3, 4, 0},
	} {
		state := got.State[(check.row*song.Speed+check.tick)*song.Channels]
		if state.PlaybackPeriod != base+check.delta || state.Period != base {
			t.Errorf("row %d tick %d: native period %d, playback period %d, want %d and %d",
				check.row, check.tick, state.Period, state.PlaybackPeriod, base, base+check.delta)
		}
	}
}
