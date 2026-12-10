package synth_test

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/opl"
)

// The chip's resampled output carries its phase and filter history from one
// read to the next, so a song rendered in small blocks, with register writes
// between them, sounds the same as one rendered in a single read.
func TestOPLOutputIsContinuousAcrossReads(t *testing.T) {
	format := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	render := func(blocks ...int) audio.Buffer[float32] {
		v, err := synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(format)
		if err != nil {
			t.Fatal(err)
		}
		requireSchedule(t, v, synth.TriggerAt(0, synth.Pitch{}, 1, 0))
		oplNote(t, v, 0)
		requireSchedule(t, v, synth.VoiceEvent{Frame: 2500, Control: synth.OPLWrite{Address: 0xA0, Value: 0x41}})
		out := audio.NewBuffer[float32](2, 4800)
		at := 0
		for _, n := range blocks {
			view := audio.Buffer[float32]{out[0][at : at+n], out[1][at : at+n]}
			if _, err := v.ReadFrames(view); err != nil {
				t.Fatal(err)
			}
			at += n
		}
		return out
	}
	whole := render(4800)
	split := render(1, 999, 1700, 2100)
	if peakOf(whole, 0, 4800) == 0 {
		t.Fatal("the note is silent")
	}
	for ch := range whole {
		if !slices.Equal(whole[ch], split[ch]) {
			t.Fatalf("channel %d differs between one read and split reads", ch)
		}
	}
}
