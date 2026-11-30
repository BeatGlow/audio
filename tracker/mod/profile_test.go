package mod_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/mod"
)

func TestRegisteredNoiseTrackerFollowsItsRestartOrderBeforeEOF(t *testing.T) {
	const header, patternSize, want = 1084, 1024, 2884
	data := make([]byte, header+3*patternSize)
	copy(data[1080:1084], "N.T.")
	copy(data[950:955], []byte{3, 1, 0, 1, 2})
	copy(data[header+2:], []byte{0xb, 2, 0, 0, 0xf, 1})
	for pattern := 1; pattern < 3; pattern++ {
		copy(data[header+pattern*patternSize+2:], []byte{0xd, 0x50})
	}
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	// B02 skips order 1, and the final D50 resumes at order 1. Its D50
	// then reaches the already visited order 2, ending the pass.
	pcm := audio.Buffer[int32]{make([]int32, want+1), make([]int32, want+1)}
	n, err := decoder.ReadFrames(pcm)
	if n != want || !errors.Is(err, io.EOF) {
		t.Fatalf("NoiseTracker pass ended at %d frames with %v, want EOF at %d", n, err, want)
	}
}

func TestProTrackerVBlankUsesF20AsSpeedAtEitherDisplayRate(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	m.Patterns[0][0][0] = mod.Cell{Effect: 0xf, Param: 0x20}
	m.Patterns[0][1][0] = mod.Cell{Effect: 0xf}
	for _, profile := range []struct {
		name   string
		timing mod.Timing
		rate   int
		frames int
	}{
		{name: "PAL 44.1 kHz", timing: mod.PALVBlank, rate: 44100, frames: 29152},
		{name: "PAL 48 kHz", timing: mod.PALVBlank, rate: 48000, frames: 31730},
		{name: "NTSC 48 kHz", timing: mod.NTSCVBlank, rate: 48000, frames: 26400},
	} {
		t.Run(profile.name, func(t *testing.T) {
			replay, config, err := mod.NewPaulaReplayWithOptions[float32](m, mod.ReplayOptions{Timing: profile.timing})
			if err != nil {
				t.Fatal(err)
			}
			p, err := tracker.NewReplayPlayer(audio.Format{
				RateHz:   profile.rate,
				Layout:   audio.Layout{audio.Mono},
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}, replay, config)
			if err != nil {
				t.Fatal(err)
			}
			// F20 renders 32 display intervals and F00 renders one before EOF.
			want := profile.frames
			n, err := p.ReadFrames(audio.Buffer[float32]{make([]float32, want+1)})
			if n != want || !errors.Is(err, io.EOF) {
				t.Fatalf("VBlank render ended at %d frames with %v, want EOF at %d", n, err, want)
			}
		})
	}
}

func TestNTSCVBlankPlaysNotesAtTheNTSCClock(t *testing.T) {
	const rate, period, sampleFrames = 48000, 428, 32
	pcm := make([]float64, sampleFrames)
	for i := range pcm {
		pcm[i] = math.Sin(2 * math.Pi * float64(i) / sampleFrames)
	}
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	m.Patterns[0][0][0] = mod.Cell{Period: period, Sample: 1}
	m.Samples[0] = mod.Sample{
		PCM: audio.Buffer[float64]{pcm}, Length: sampleFrames, LoopLength: sampleFrames, Volume: 64,
	}
	replay, config, err := mod.NewPaulaReplayWithOptions[float64](m, mod.ReplayOptions{Timing: mod.NTSCVBlank})
	if err != nil {
		t.Fatal(err)
	}
	p, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: rate, Layout: audio.Layout{audio.Mono}, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float64, rate)
	if _, err := p.ReadFrames(audio.Buffer[float64]{out}); err != nil {
		t.Fatal(err)
	}
	first, last, crossings := 0, 0, 0
	negative := false
	for i := 1024; i < len(out); i++ {
		if out[i] < -0.1 {
			negative = true
		}
		if negative && out[i] > 0.1 {
			negative = false
			if crossings == 0 {
				first = i
			}
			last = i
			crossings++
		}
	}
	const wantHz = 3579545.0 / (period * sampleFrames)
	gotHz := float64((crossings-1)*rate) / float64(last-first)
	if crossings < 200 || math.Abs(gotHz-wantHz) > 0.02 {
		t.Fatalf("NTSC playback pitch = %.4f Hz, want %.4f Hz", gotHz, wantHz)
	}
}
