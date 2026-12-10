package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMKeyOffCanMuteAndRestoreAPlayingSampleWithoutRetrigger(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:4]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x14, Param: 2}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x0c, Param: 32}
	song.Patterns[0][3][0] = xm.Cell{Note: 61, Volume: 0x30, Effect: 0x14}
	out, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" {
		t.Fatalf("XM stopped before its key-off commands completed: %s", out.Terminal)
	}
	for _, check := range []struct{ row, tick, volume int }{
		{1, 1, 54}, {1, 2, 0}, {1, 4, 0}, {2, 0, 32}, {3, 0, 32},
	} {
		i := check.row*song.Speed + check.tick
		state := out.State[i*song.Channels]
		if state.Volume != check.volume || state.Period != out.State[0].Period {
			t.Errorf("row %d tick %d volume/period = %d/%d, want %d/%d", check.row, check.tick,
				state.Volume, state.Period, check.volume, out.State[0].Period)
		}
		var peak float32
		for _, sample := range out.Samples[i*1920 : (i+1)*1920] {
			peak = max(peak, sample, -sample)
		}
		if (peak == 0) != (check.volume == 0) {
			t.Errorf("row %d tick %d peak = %g with volume %d", check.row, check.tick, peak, check.volume)
		}
	}
}
