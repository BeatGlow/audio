package main

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func BenchmarkWarmedXM(b *testing.B) {
	song, err := xm.Parse(fixture(b, "baseline-check.xm"))
	if err != nil {
		b.Fatal(err)
	}
	song.Orders = []uint8{0, 1}
	for _, pattern := range song.Patterns[:2] {
		for _, row := range pattern {
			clear(row)
		}
	}
	song.Patterns[0][0][0] = xm.Cell{Note: 49, Instrument: 1}
	song.Patterns[0][0][1] = xm.Cell{Note: 61, Instrument: 1}
	song.Patterns[0][0][2] = xm.Cell{Effect: 13}
	for index, row := range song.Patterns[1] {
		command := uint8(0x61)
		if index%2 != 0 {
			command = 0x71
		}
		row[0] = xm.Cell{Volume: command}
	}
	song.Patterns[1][63][3] = xm.Cell{Effect: 11, Param: 1}
	for _, size := range []int{256, 960} {
		b.Run(fmt.Sprintf("block-%d", size), func(b *testing.B) {
			native, config, err := xm.NewReplay[float32](song)
			if err != nil {
				b.Fatal(err)
			}
			config.MixGain = .5
			player, err := sequencer.NewReplayPlayer(audio.Format{
				RateHz:   48000,
				Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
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
				b.Fatal("did not reach the sustained order")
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
