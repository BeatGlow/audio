package main

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMNoteDelayRetriggerAndCutUseTheirNativeTicks(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Volume: 0xc0, Effect: 0x0e, Param: 0xd2}
	song.Patterns[0][1][0] = xm.Cell{Effect: 0x0e, Param: 0x93}
	song.Patterns[0][2][0] = xm.Cell{Effect: 0x0e, Param: 0xc1}
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Terminal != "EOF" {
		t.Fatalf("XM did not execute all note timing effects: %s", got.Terminal)
	}
	const tick = 960
	delay, retrigger, cut := 2*tick, (song.Speed+3)*tick, (2*song.Speed+1)*tick
	for _, sample := range got.Samples[:2*delay] {
		if sample != 0 {
			t.Fatal("delayed note started early")
		}
	}
	first := got.Samples[2*delay : 2*(delay+64)]
	if first[2] == 0 || first[3] != 0 {
		t.Fatal("delayed trigger did not play with its volume-column pan")
	}
	if !slices.Equal(first, got.Samples[2*retrigger:2*(retrigger+64)]) {
		t.Fatal("retrigger did not restart the sample at its first frame")
	}
	for _, sample := range got.Samples[2*cut:] {
		if sample != 0 {
			t.Fatal("note cut left the voice audible")
		}
	}
}

func TestXMDelayedKeyOffRestartsEnvelopeWithoutPublishingPan(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:2]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Volume: 0xc8}
	song.Patterns[0][1][0] = xm.Cell{Note: 97, Volume: 0xc0, Effect: 0x0e, Param: 0xd2}
	song.Instruments[0].Volume = xm.Envelope{Flags: 1, Points: []xm.EnvelopePoint{
		{Tick: 0, Value: 64}, {Tick: 1, Value: 0},
	}}
	song.Instruments[0].Fadeout = 32768
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	const tickFrames = 960
	delay := (song.Speed + 2) * tickFrames
	var peak float32
	for frame := delay; frame < delay+tickFrames; frame++ {
		left, right := got.Samples[2*frame], got.Samples[2*frame+1]
		if left != right {
			t.Fatalf("delayed key-off changed the audible pan at frame %d: %g, %g", frame, left, right)
		}
		peak = max(peak, left, -left)
	}
	if peak < .01 {
		t.Fatalf("delayed key-off left the volume envelope silent: peak %g", peak)
	}
}
