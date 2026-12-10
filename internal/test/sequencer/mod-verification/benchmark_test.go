package main

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func BenchmarkWarmedMOD(b *testing.B) {
	raw, err := documents.ReadFile("reference/testdata/baseline-check.mod")
	if err != nil {
		b.Fatal(err)
	}
	song, err := mod.Parse(raw)
	if err != nil {
		b.Fatal(err)
	}
	song.SongLength = 2
	song.Patterns[0] = mod.Pattern{}
	song.Patterns[0][0][0] = mod.Cell{
		Sample: 1,
		Period: 428,
	}
	song.Patterns[0][0][1] = mod.Cell{
		Sample: 1,
		Period: 508,
	}
	song.Patterns[0][0][2] = mod.Cell{Effect: 13}
	for row := range song.Patterns[1] {
		argument := uint8(1)
		if row&1 != 0 {
			argument = 16
		}
		song.Patterns[1][row][0] = mod.Cell{
			Effect: 10,
			Param:  argument,
		}
	}
	song.Patterns[1][63][3] = mod.Cell{
		Effect: 11,
		Param:  1,
	}
	for _, size := range []int{256, 960} {
		b.Run(fmt.Sprintf("block-%d", size), func(b *testing.B) {
			native, config, err := mod.NewReplay[float32](song, mod.WithSoftware())
			if err != nil {
				b.Fatal(err)
			}
			config.MixGain = .5
			player, err := sequencer.NewReplayPlayer(audio.Format{
				RateHz: 48000,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				},
			}, native, config)
			if err != nil {
				b.Fatal(err)
			}
			block := audio.Buffer[float32]{make([]float32, size), make([]float32, size)}
			for range 48000 / size {
				if _, err := player.ReadFrames(block); err != nil {
					b.Fatal(err)
				}
			}
			if player.Position().Order != 1 {
				b.Fatal("did not reach the steady-state orders")
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := player.ReadFrames(block); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
