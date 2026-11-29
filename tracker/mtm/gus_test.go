package mtm

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestRenaissanceGUSStopsAfterTheTwoInterpolatedTailFrames(t *testing.T) {
	// The original editor's one-shot ends after 596 chip frames. The two
	// references agree on which frames read into the next uploaded slot.
	const end = 596
	for _, fixture := range []struct {
		name string
		next uint8
		tail [2]float64
	}{
		{
			"positive next byte",
			232,
			[2]float64{2.133, 4.210},
		},
		{
			"negative next byte",
			24,
			[2]float64{-0.575, -3.464},
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			module := &Module{Channels: 1}
			for _, value := range []uint8{145, fixture.next} {
				samples := make([]float64, 256)
				for i := range samples {
					samples[i] = float64(int(value)-128) / 128
				}
				module.Samples = append(module.Samples, Sample{
					Bits:   8,
					Volume: 60,
					PCM:    audio.Buffer[float64]{samples},
				})
			}
			bus := newGUSBus(module)
			state := channelState{
				sample: 1,
				volume: 60,
			}
			state.native.start(24, 0)
			bus.trigger(0, &state, 0)
			var frames [end + 20]float64
			for i := range frames {
				frames[i] = float64(bus.sample()[0])
			}
			plateau := frames[160]
			if plateau == 0 {
				t.Fatal("the one-shot did not reach its settled level")
			}
			for i, level := range frames[160 : end-2] {
				if level != plateau {
					t.Fatalf("one-shot level at chip frame %d = %g, want %g", i+160, level, plateau)
				}
			}
			for i, want := range fixture.tail {
				if got := frames[end-2+i] / plateau; math.Abs(got-want) > 0.05 {
					t.Errorf(
						"tail chip frame %d relative to the settled level = %.3f, want %.3f within 0.05",
						i,
						got,
						want,
					)
				}
			}
			for i, level := range frames[end:] {
				if level != 0 {
					t.Fatalf("one-shot still sounds at chip frame %d: %g", i+end, level)
				}
			}
		})
	}
}
