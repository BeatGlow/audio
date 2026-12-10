package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMTremoloChangesLoudnessWithoutChangingTheChannelVolume(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:4]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Volume: 0x30, Effect: 0x0e, Param: 0x72}
	song.Patterns[0][1][0] = xm.Cell{Effect: 7, Param: 0x8f}
	song.Patterns[0][2][0] = xm.Cell{Effect: 7}
	song.Patterns[0][3][0] = xm.Cell{Effect: 0x0c, Param: 32}
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM stopped while playing tremolo: %s", got.Terminal)
	}
	for _, check := range []struct {
		row, tick int
		silent    bool
	}{
		{1, 0, false}, {1, 1, false}, {2, 0, false},
		{2, 1, true}, {2, 4, true}, {3, 0, false},
	} {
		i := check.row*song.Speed + check.tick
		state := got.State[i*song.Channels]
		if state.Volume != 32 {
			t.Errorf("row %d tick %d changed the channel volume to %d", check.row, check.tick, state.Volume)
		}
		var peak float32
		for _, sample := range got.Samples[i*1920 : (i+1)*1920] {
			peak = max(peak, sample, -sample)
		}
		if (peak == 0) != check.silent {
			t.Errorf("row %d tick %d peak = %g, expected silence: %t", check.row, check.tick, peak, check.silent)
		}
	}
}
