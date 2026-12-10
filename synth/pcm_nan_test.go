package synth_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

// A NaN sample renders as silence, the unsigned 8-bit midpoint 128 (tag C,
// approved by the user). The Impulse Tracker cubic overflows on these finite
// taps: at a whole-frame cursor it multiplies an infinite coefficient by a
// zero fraction, which is NaN under IEEE 754 (tag S).
func TestPCMVoiceRendersNaNAsSilence(t *testing.T) {
	clip := []float64{0, math.MaxFloat64, -math.MaxFloat64, 0}
	format := audio.Format{RateHz: 8, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64}}
	instrument, err := synth.NewPCMInstrument[uint8](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{clip},
		Format:  format,
		RootHz:  8,
		Mixer:   synth.PCMImpulseTracker,
	})
	if err != nil {
		t.Fatal(err)
	}
	output := audio.Format{RateHz: 8, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}}
	voice, err := instrument.NewVoice(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := voice.Schedule(synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchSampleStep, Value: 1}, 1, 1)); err != nil {
		t.Fatal(err)
	}
	buf := audio.Buffer[uint8]{make([]uint8, 1)}
	if n, err := voice.ReadFrames(buf); n != 1 || err != nil {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	if got := buf[0][0]; got != 128 {
		t.Errorf("NaN sample = %d, want silence 128", got)
	}
}
