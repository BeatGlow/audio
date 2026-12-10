package main

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
)

func TestS3MDriverPanUsesThePhysicalChannel(t *testing.T) {
	m, err := s3m.Parse(fixtureData(t, "s3m"))
	if err != nil {
		t.Fatal(err)
	}
	m.Speed, m.BPM, m.MasterVolume = 6, 125, 0xb0
	m.HasPan = false
	m.ChannelSettings[0] = 0
	m.Patterns[0] = s3m.Pattern{}
	m.Patterns[0][0][0] = s3m.Cell{
		HasNote:    true,
		Note:       0x40,
		Instrument: 1,
	}
	m.Samples[0].Flags = 1
	m.Samples[0].PCM = audio.Buffer[float64]{{.25, -.25}}
	m.Samples[0].LoopStart, m.Samples[0].LoopEnd = 0, 2

	for _, tc := range []struct {
		name   string
		clock  s3m.Clock
		louder int
	}{
		{
			"SB Pro physical channel 0",
			s3m.SoundBlasterClock,
			1,
		},
		{
			"GUS physical channel 0",
			s3m.GravisClock,
			0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, config, err := s3m.NewReplay[float64](m, s3m.WithClock(tc.clock))
			if err != nil {
				t.Fatal(err)
			}
			format := stereoFloat(48000)
			format.Encoding.Bits = 64
			player, err := sequencer.NewReplayPlayer(format, r, config)
			if err != nil {
				t.Fatal(err)
			}
			pcm := audio.Buffer[float64]{make([]float64, 4800), make([]float64, 4800)}
			if n, err := player.ReadFrames(pcm); err != nil || n != 4800 {
				t.Fatalf("ReadFrames returned %d, %v", n, err)
			}
			var energy [2]float64
			for ch, plane := range pcm {
				for _, sample := range plane[2400:] {
					energy[ch] += sample * sample
				}
				energy[ch] = math.Sqrt(energy[ch] / 2400)
			}
			if level := energy[tc.louder]; level < .02 || level < 2*energy[1-tc.louder] {
				t.Errorf("channel %d should dominate, stereo RMS was %v", tc.louder, energy)
			}
		})
	}
}

func TestS3MFinetuneAppliesToTheNextNote(t *testing.T) {
	m, err := s3m.Parse(fixtureData(t, "s3m"))
	if err != nil {
		t.Fatal(err)
	}
	const rate = 48000
	const row = 5759
	m.Speed, m.BPM = 6, 125
	m.ChannelSettings[0] = 0
	m.Patterns[0] = s3m.Pattern{}
	m.Patterns[0][0][0] = s3m.Cell{
		HasNote:    true,
		Note:       0x40,
		Instrument: 1,
	}
	m.Patterns[0][1][0] = s3m.Cell{
		HasEffect: true,
		Command:   19,
		Param:     0x27,
	}
	m.Patterns[0][2][0] = s3m.Cell{
		HasNote: true,
		Note:    0x40,
	}
	wave := make([]float64, 32)
	for i := range wave {
		wave[i] = .5 * math.Sin(2*math.Pi*float64(i)/32)
	}
	m.Samples[0].PCM = audio.Buffer[float64]{wave}
	m.Samples[0].Flags = 1
	m.Samples[0].LoopStart, m.Samples[0].LoopEnd = 0, int64(len(wave))
	r, config, err := s3m.NewReplay[float64](m, s3m.WithClock(s3m.GravisClock))
	if err != nil {
		t.Fatal(err)
	}
	format := stereoFloat(rate)
	format.Encoding.Bits = 64
	player, err := sequencer.NewReplayPlayer(format, r, config)
	if err != nil {
		t.Fatal(err)
	}
	pcm := audio.Buffer[float64]{make([]float64, 3*row), make([]float64, 3*row)}
	if n, err := player.ReadFrames(pcm); err != nil || n != 3*row {
		t.Fatalf("ReadFrames returned %d, %v", n, err)
	}
	for i := range 3 {
		signal := pcm[0][i*row+900 : (i+1)*row-400]
		base := demoqa.BandLevel(signal, 260.9, rate)
		fine := demoqa.BandLevel(signal, 273.3, rate)
		if i < 2 && base < 2*fine || i == 2 && fine < 2*base {
			t.Errorf("row %d: base and finetuned note levels = %.5f, %.5f", i, base, fine)
		}
	}
}
