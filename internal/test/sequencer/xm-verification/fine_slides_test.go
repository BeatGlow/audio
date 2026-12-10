package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMFineVolumeSlidesApplyOnlyOnTheFirstTick(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:7]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Volume: 0x30}
	song.Patterns[0][1][0] = xm.Cell{Volume: 0x93, Effect: 0x0e, Param: 0xa2}
	song.Patterns[0][2][0] = xm.Cell{Volume: 0x90, Effect: 0x0e, Param: 0xa0}
	song.Patterns[0][3][0] = xm.Cell{Volume: 0x84, Effect: 0x0e, Param: 0xb1}
	song.Patterns[0][4][0] = xm.Cell{Volume: 0x80, Effect: 0x0e, Param: 0xb0}
	song.Patterns[0][5][0] = xm.Cell{Effect: 0x0e, Param: 0xaf}
	song.Patterns[0][6][0] = xm.Cell{Effect: 0x0e, Param: 0xa0}
	got, err := render(song, 48000, 113, 48000, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM did not finish its fine volume slides: %s", got.Terminal)
	}
	for row, want := range []int{32, 37, 39, 34, 33, 48, 63} {
		for tick := range song.Speed {
			i := (row*song.Speed + tick) * song.Channels
			if volume := got.State[i].Volume; volume != want {
				t.Errorf("row %d tick %d volume = %d, want %d", row, tick, volume, want)
			}
		}
	}
}

func TestXMFineAndExtraFinePitchSlidesKeepIndependentMemory(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:8]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x0e, Param: 0x13}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x0e, Param: 0x10}
	song.Patterns[0][3][0] = xm.Cell{Effect: 0x21, Param: 0x12}
	song.Patterns[0][4][0] = xm.Cell{Effect: 0x21, Param: 0x10}
	song.Patterns[0][5][0] = xm.Cell{Effect: 0x0e, Param: 0x22}
	song.Patterns[0][6][0] = xm.Cell{Effect: 0x21, Param: 0x21}
	song.Patterns[0][7][0] = xm.Cell{Effect: 0x0e, Param: 0x20}
	got, err := render(song, 48000, 113, 48000, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM did not finish its fine pitch slides: %s", got.Terminal)
	}
	base := got.State[0].Period
	for row, delta := range []int{0, -12, -24, -26, -28, -20, -19, -11} {
		for tick := range song.Speed {
			i := (row*song.Speed + tick) * song.Channels
			state := got.State[i]
			if state.Period != base+delta || state.PlaybackPeriod != state.Period {
				t.Errorf("row %d tick %d native/playback periods = %d/%d, want %d", row, tick, state.Period, state.PlaybackPeriod, base+delta)
			}
		}
	}
}
