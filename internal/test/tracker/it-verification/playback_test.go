package main

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker/it"
)

func constantInstrumentSong(rows int) *it.Module {
	pattern := make(it.Pattern, rows)
	sample := it.Sample{
		GlobalVolume: 64, Volume: 64, C5Speed: 8363,
		Flags: 17, Length: 4, LoopEnd: 4, PCM: audio.Buffer[float64]{{.2, .2, .2, .2}},
	}
	instrument := it.Instrument{GlobalVolume: 128, Pan: 128, NewNoteAction: 1}
	for i := range instrument.Keys {
		instrument.Keys[i] = it.Key{Note: uint8(i), Sample: 1}
	}
	song := &it.Module{
		Orders: []uint8{0, 255}, Patterns: []it.Pattern{pattern}, Speed: 4, BPM: 125,
		GlobalVolume: 128, MixVolume: 128, Separation: 128, Flags: 1 | 4 | 8,
		Samples: []it.Sample{sample}, Instruments: []it.Instrument{instrument},
	}
	song.ChannelPan[0], song.ChannelVolume[0] = 32, 64
	return song
}

func TestITPastNoteCutLeavesTheForegroundPlaying(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 64}
	song.Patterns[0][2][0] = it.Cell{Mask: 8, Command: 19, Param: 0x70}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("instrument replay ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	first := out.samples[32]
	second := out.samples[2*rowFrames+32]
	third := out.samples[4*rowFrames+32]
	if first <= .01 || math.Abs(float64(second-2*first)) > .00001 || math.Abs(float64(third-first)) > .00001 {
		t.Fatalf("foreground, overlapping notes and past-note cut rendered %g, %g, %g", first, second, third)
	}
}

func TestITRowDelayAndNoteDelayKeepTheNativeTickBoundaries(t *testing.T) {
	song := constantInstrumentSong(2)
	song.BPM = 127
	song.Patterns[0][0][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 19, Param: 0xd2}
	song.Patterns[0][0][1] = it.Cell{Mask: 8, Command: 19, Param: 0xe1}
	const rate = 44100
	const tickFrames = rate * 5 / (2 * 127)
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	small, err := render(song, rate, rate, 113, true, options)
	if err != nil || small.terminal != "EOF" {
		t.Fatalf("delayed replay ended with %s, %v", small.terminal, err)
	}
	large, err := render(song, rate, rate, 1024, true, options)
	if err != nil || !slices.Equal(small.samples, large.samples) || !slices.Equal(small.ticks, large.ticks) {
		t.Fatalf("the read size changed delayed replay, %v", err)
	}
	if len(small.ticks) != 12 || small.ticks[8].Position.Row != 1 || small.ticks[8].Frame != 8*tickFrames {
		t.Fatalf("row delay did not extend the first row: %+v", small.ticks)
	}
	for _, sample := range small.samples[:4*tickFrames] {
		if sample != 0 {
			t.Fatal("the delayed note sounded before tick 2")
		}
	}
	if small.samples[4*tickFrames] == 0 {
		t.Fatal("the delayed note stayed silent on tick 2")
	}
}
