package main

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
)

func TestS3MMixesAdLibAndPCMAcrossNoteControls(t *testing.T) {
	m, err := s3m.Parse(fixtureData(t, "s3m"))
	if err != nil {
		t.Fatal(err)
	}
	const rate = 48000
	const row = 5760
	m.Speed, m.BPM = 6, 125
	m.MasterVolume |= 128
	m.ChannelSettings[1] = 16
	m.Samples[0].PCM = audio.Buffer[float64]{{.125, .125}}
	m.Samples[0].Flags = 1
	m.Samples[0].LoopStart, m.Samples[0].LoopEnd = 0, 2
	m.Samples = append(m.Samples, s3m.Sample{
		Type:    2,
		Volume:  63,
		C2Speed: 8363,
		AdLib:   [12]uint8{0x21, 0x21, 0x3f, 0, 0xf0, 0xf0, 0x0f, 0x0f, 0, 0, 1},
	})
	m.Patterns[0] = s3m.Pattern{}
	m.Patterns[0][0][0] = s3m.Cell{
		HasNote:    true,
		Note:       0x40,
		Instrument: 1,
	}
	m.Patterns[0][0][1] = s3m.Cell{
		HasNote:    true,
		HasVolume:  true,
		Note:       0x40,
		Instrument: 2,
	}
	m.Patterns[0][1][1] = s3m.Cell{
		HasVolume: true,
		Volume:    63,
	}
	m.Patterns[0][2][1] = s3m.Cell{
		HasNote: true,
		Note:    0x50,
	}
	m.Patterns[0][3][1] = s3m.Cell{
		HasNote: true,
		Note:    254,
	}

	render := func(block int) audio.Buffer[float32] {
		t.Helper()
		replay, config, err := s3m.NewReplay[float32](m, s3m.WithClock(s3m.SoundBlasterClock))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(stereoFloat(rate), replay, config)
		if err != nil {
			t.Fatal(err)
		}
		rendered := audio.Buffer[float32]{make([]float32, 4*row), make([]float32, 4*row)}
		for start := 0; start < len(rendered[0]); {
			end := min(len(rendered[0]), start+block)
			dst := audio.Buffer[float32]{rendered[0][start:end], rendered[1][start:end]}
			if n, err := player.ReadFrames(dst); err != nil || n != end-start {
				t.Fatalf("ReadFrames = %d, %v", n, err)
			}
			start = end
		}
		return rendered
	}
	mixed, second := render(113), render(1024)
	if !slices.Equal(mixed[0], second[0]) || !slices.Equal(mixed[1], second[1]) {
		t.Fatal("mixed output changed with read size")
	}
	m.ChannelSettings[1] = 255
	pcm := render(1024)
	if max(pcm[0][row], pcm[1][row]) <= 0 {
		t.Fatal("PCM channel did not play")
	}
	for number, hz := range []float64{0, 260, 520, 0} {
		const skip = row / 2
		signal := make([]float64, row-skip)
		peak := 0.0
		for i := range signal {
			frame := number*row + skip + i
			signal[i] = float64(mixed[0][frame] - pcm[0][frame]*(2.0/3.0))
			peak = max(peak, math.Abs(signal[i]))
		}
		if hz == 0 {
			if peak > .006 {
				t.Errorf("row %d: muted or released AdLib peak = %.5f", number, peak)
			}
		} else if fundamental := demoqa.BandLevel(signal, hz, rate); fundamental < .07 {
			t.Errorf("row %d: %.0f Hz level = %.5f", number, hz, fundamental)
		}
	}
}
