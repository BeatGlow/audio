package stm_test

import (
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/stm"
)

func TestSTMTempoChangeKeepsTheFirstTickAtTheOldRate(t *testing.T) {
	m, err := stm.Parse(moduleFixture(21))
	if err != nil {
		t.Fatal(err)
	}
	m.Tempo = 0x60
	m.Patterns[0][0][0].Param = 0x4f
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	for _, tc := range []struct {
		name       string
		driver     stm.Driver
		boundaries [4]int
	}{
		{
			"2.2",
			stm.ST22,
			[4]int{979, 2179, 3379, 4579},
		},
		{
			"2.24",
			stm.ST224,
			[4]int{979, 2179, 3379, 4579},
		},
		{
			"2.3",
			stm.ST23,
			[4]int{960, 2130, 3300, 4470},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, config, err := stm.NewReplay[float32](m, stm.WithDriver(tc.driver))
			if err != nil {
				t.Fatal(err)
			}
			p, err := sequencer.NewReplayPlayer(format, r, config)
			if err != nil {
				t.Fatal(err)
			}
			frames := tc.boundaries[3]
			buf := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
			start := 0
			for i, boundary := range tc.boundaries {
				for _, end := range []int{boundary - 1, boundary} {
					dst := audio.Buffer[float32]{buf[0][start:end], buf[1][start:end]}
					if n, err := p.ReadFrames(dst); err != nil || n != end-start {
						t.Fatalf("read to frame %d returned %d, %v", end, n, err)
					}
					start = end
					tick := i
					if end == boundary {
						tick++
					}
					if got, want := p.Position(), (sequencer.Position{
						Row:  tick / 4,
						Tick: tick % 4,
					}); got != want {
						t.Errorf("frame %d: position %+v, want %+v", end, got, want)
					}
				}
			}
			if !slices.Equal(buf[0], buf[1]) {
				t.Fatal("PCM mono mix differs between stereo planes")
			}
			audible := slices.ContainsFunc(buf[0], func(v float32) bool { return v != 0 })
			if !audible {
				t.Fatal("the looped sample did not play")
			}
			if got, err := p.SeekTime(80 * time.Millisecond); err != nil || got != 80*time.Millisecond {
				t.Fatalf("SeekTime returned %v, %v", got, err)
			}
			repeat := audio.Buffer[float32]{make([]float32, 513), make([]float32, 513)}
			if n, err := p.ReadFrames(repeat); err != nil || n != 513 || !slices.Equal(repeat[0], buf[0][3840:4353]) {
				t.Fatalf("seek did not reproduce PCM: %d frames, %v", n, err)
			}
		})
	}
}
