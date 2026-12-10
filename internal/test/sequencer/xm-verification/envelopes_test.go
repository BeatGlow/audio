package main

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func TestXMNoteWithoutInstrumentKeepsTheRunningFadeoutSpeed(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	first := song.Instruments[0]
	first.Volume = xm.Envelope{Flags: 1, Points: []xm.EnvelopePoint{{Tick: 0, Value: 64}}}
	first.Fadeout = 1024
	second := first
	second.Fadeout = 4096
	song.Instruments = []xm.Instrument{first, second}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Note: 97, Instrument: 2}
	song.Patterns[0][2][0] = xm.Cell{Note: 49}
	changed, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0][1][0].Instrument = 1
	original, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Terminal != "EOF" || original.Terminal != "EOF" || !slices.Equal(changed.Samples, original.Samples) {
		t.Fatal("a note without an instrument column changed the running fadeout")
	}
}

func TestXMPanEnvelopeAndInstrumentFadeoutDriveTheStereoVoice(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][1][0] = xm.Cell{Note: 97}
	inst := &song.Instruments[0]
	inst.Volume = xm.Envelope{Flags: 1, Points: []xm.EnvelopePoint{{Tick: 0, Value: 64}}}
	inst.Pan = xm.Envelope{Flags: 1, Points: []xm.EnvelopePoint{{Tick: 0, Value: 32}, {Tick: 1, Value: 0}, {Tick: 2, Value: 64}}}
	inst.Fadeout = 8192
	got, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	inst.Fadeout = 0
	full, err := render(song, 48000, 1024, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	power := func(samples []float32, tick int) [2]float64 {
		var total [2]float64
		for f := tick * 960; f < (tick+1)*960; f++ {
			for ch := range total {
				x := float64(samples[f*2+ch])
				total[ch] += x * x
			}
		}
		return total
	}
	for tick, want := range []float64{0.25, 0, 0.5} {
		actual := power(got.Samples, tick)
		if total := actual[0] + actual[1]; total < .1 || math.Abs(actual[1]/total-want) > 1e-6 {
			t.Errorf("tick %d power %v, want right fraction %g", tick, actual, want)
		}
	}
	for i, level := range []float64{.75, .5, .25, 0} {
		tick := song.Speed + i
		actual, reference := power(got.Samples, tick), power(full.Samples, tick)
		want := (reference[0] + reference[1]) * level * level
		if math.Abs(actual[0]+actual[1]-want) > 1e-5 {
			t.Errorf("release tick %d had stereo power %v, want %g combined", i, actual, want)
		}
	}
}

func TestXMInstrumentAutoVibratoSweepsOverTheFirstTicks(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:1]
	clear(song.Patterns[0][0])
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	inst := &song.Instruments[0]
	inst.VibratoType, inst.VibratoSweep, inst.VibratoDepth, inst.VibratoRate = 1, 2, 8, 32
	out, err := render(song, 44100, 113, 44100, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" || len(out.Ticks) != 5 {
		t.Fatalf("incomplete instrument vibrato replay: %s", out.Terminal)
	}
	base := out.State[0].Period
	for tick, delta := range []int{-4, -8, -8, 8, 8} {
		state := out.State[tick*song.Channels]
		if state.PlaybackPeriod != base+delta || state.Period != base {
			t.Errorf("tick %d native/playback period %d/%d, want %d/%d", tick, state.Period, state.PlaybackPeriod, base, base+delta)
		}
	}
}

func TestXMEnvelopePositionTakesEffectOnTheCommandTick(t *testing.T) {
	song, err := xm.Parse(fixture(t, "calibration.xm"))
	if err != nil {
		t.Fatal(err)
	}
	song.Patterns[0] = song.Patterns[0][:3]
	for _, row := range song.Patterns[0] {
		clear(row)
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1, Effect: 0x15, Param: 4}
	inst := &song.Instruments[0]
	inst.Volume = xm.Envelope{Flags: 1, Points: []xm.EnvelopePoint{
		{Tick: 0, Value: 64}, {Tick: 4, Value: 0}, {Tick: 10, Value: 64},
	}}
	out, err := render(song, 48000, 113, 48000, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Terminal != "EOF" {
		t.Fatalf("XM stopped at the envelope position command: %s", out.Terminal)
	}
	var nextPeak float32
	for i, sample := range out.Samples[:3840] {
		if i < 1920 && sample != 0 {
			t.Fatalf("the first tick played before the envelope seek: sample %d was %g", i, sample)
		}
		if i >= 1920 {
			nextPeak = max(nextPeak, sample, -sample)
		}
	}
	if nextPeak < .01 {
		t.Fatalf("envelope did not advance from the new position: peak %g", nextPeak)
	}
}
