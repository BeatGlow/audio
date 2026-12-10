package main

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMArpeggioTracksNativeTickOrderAtNonDefaultSpeed(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Param: 0x37}
	got, err := render(song, 44100, 113, 44100, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM stopped on arpeggio: %s", got.Terminal)
	}
	base := got.State[0].Period
	for i, delta := range []int{0, -192, 0, -448, -192, 0} {
		tick := song.Speed + i
		state := got.State[tick*song.Channels]
		if state.PlaybackPeriod != base+delta || state.Period != base {
			t.Errorf("tick %d: playback/native periods %d/%d, expected %d/%d", tick, state.PlaybackPeriod, state.Period, base+delta, base)
		}
	}
}
