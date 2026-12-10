package mod_test

import (
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestMODPatternBreakPlaysPendingLoopBeforeStoppingAtSongCycle(t *testing.T) {
	module := &mod.Module{
		SongLength: 2,
		Orders:     [128]uint8{0, 1},
		Patterns:   make([]mod.Pattern, 2),
	}
	// This is the order flow from OpenMPT's PatLoop-Break fixture.
	// The second D00 revisits an order with a pending E61 count. This pass
	// must reach row 34, whose B00 returns to the original loop state.
	module.Patterns[0][0][0] = mod.Cell{Effect: 0xe, Param: 0x60}
	module.Patterns[0][3][1] = mod.Cell{Effect: 0xd}
	module.Patterns[0][5][0] = mod.Cell{Effect: 0xe, Param: 0x61}
	module.Patterns[0][34][0] = mod.Cell{Effect: 0xb}
	module.Patterns[1][0][0] = mod.Cell{Effect: 0xb}
	module.Patterns[1][0][1] = mod.Cell{Effect: 0xd, Param: 4}
	const rate, wantFrames = 44100, 227562
	replay, config, err := mod.NewReplay[float64](module, mod.WithPaula())
	if err != nil {
		t.Fatal(err)
	}
	config.StopAtOrderLoop = true
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.Mono},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	buffer := audio.Buffer[float64]{make([]float64, wantFrames+1)}
	n, err := player.ReadFrames(buffer)
	if !errors.Is(err, io.EOF) || n != wantFrames {
		t.Fatalf("playback returned %d frames and %v, want %d frames and EOF", n, err, wantFrames)
	}
}
