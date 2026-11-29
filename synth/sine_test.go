package synth_test

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestSineControlsApplyAtTheSameFramesAcrossReadSizes(t *testing.T) {
	instrument := synth.Sine[uint8]{}
	format := audio.Format{
		RateHz: 8,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	twoHz := synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}
	oneHz := synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 1,
	}
	events := []synth.VoiceEvent{
		synth.CutAt(17),
		synth.TriggerAt(2, twoHz, 0.5, 0),
		synth.SetGainAt(2, 0.75),
		synth.SetPitchAt(4, oneHz),
		synth.SetPanAt(4, 1),
		synth.FadeAt(6, 2),
		synth.TriggerAt(9, twoHz, 1, 0),
		synth.SetPanAt(9, -1),
		synth.SetPitchAt(10, oneHz),
		synth.RetriggerAt(11, 0, false),
		synth.ReleaseAt(13),
		synth.TriggerAt(14, twoHz, 0.5, 0),
	}
	wantLeft := []uint8{128, 128, 128, 224, 128, 128, 128, 128, 128, 128, 255, 128, 219, 128, 128, 192, 128, 128}
	wantRight := []uint8{128, 128, 128, 224, 128, 60, 32, 94, 128, 128, 128, 128, 128, 128, 128, 128, 128, 128}

	for _, read := range []struct {
		name string
		size int
	}{
		{
			name: "whole phrase",
			size: len(wantLeft),
		},
		{
			name: "blocks that cross note boundaries",
			size: 3,
		},
	} {
		t.Run(read.name, func(t *testing.T) {
			voice, err := instrument.NewVoice(format)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range events {
				if err := voice.Schedule(event); err != nil {
					t.Fatal(err)
				}
			}
			if voice.Active() {
				t.Fatal("voice is active before the scheduled note")
			}

			left, right := make([]uint8, len(wantLeft)), make([]uint8, len(wantRight))
			for start := 0; start < len(left); start += read.size {
				end := min(len(left), start+read.size)
				n, err := voice.ReadFrames(audio.Buffer[uint8]{left[start:end], right[start:end]})
				if n != end-start || err != nil {
					t.Fatalf("read returned %d frames and %v, want %d frames", n, err, end-start)
				}
			}
			if !slices.Equal(left, wantLeft) || !slices.Equal(right, wantRight) {
				t.Fatalf("left PCM = %v, want %v; right PCM = %v, want %v", left, wantLeft, right, wantRight)
			}
			if voice.Active() {
				t.Fatal("voice is active after the scheduled cut")
			}
		})
	}
}

func TestSineRejectsInvalidEventsWithoutChangingEitherVoice(t *testing.T) {
	instrument := synth.Sine[float32]{}
	format := audio.Format{
		RateHz: 8,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	other, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	pitch := synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}
	if err := voice.Schedule(synth.TriggerAt(1, pitch, 0.5, 0)); err != nil {
		t.Fatal(err)
	}
	buffer := audio.Buffer[float32]{make([]float32, 2)}
	if n, err := voice.ReadFrames(buffer); n != 2 || err != nil || !voice.Active() {
		t.Fatalf("triggered voice read %d frames with %v, active = %t", n, err, voice.Active())
	}

	for _, invalid := range []struct {
		name  string
		event synth.VoiceEvent
	}{
		{
			name:  "past cut",
			event: synth.CutAt(1),
		},
		{
			name:  "sample offset",
			event: synth.TriggerAt(2, pitch, 0.5, 1),
		},
		{
			name: "sample step",
			event: synth.SetPitchAt(2, synth.Pitch{
				Kind:  synth.PitchSampleStep,
				Value: 1,
			}),
		},
		{
			name:  "nonfinite gain",
			event: synth.SetGainAt(2, math.NaN()),
		},
		{
			name:  "pan outside stereo field",
			event: synth.SetPanAt(2, -2),
		},
		{
			name:  "empty fade",
			event: synth.FadeAt(2, 0),
		},
		{
			name:  "missing control",
			event: synth.VoiceEvent{Frame: 2},
		},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if err := voice.Schedule(invalid.event); err == nil {
				t.Fatal("accepted an invalid event")
			}
		})
	}

	if err := voice.Schedule(synth.CutAt(3)); err != nil {
		t.Fatal(err)
	}
	if n, err := voice.ReadFrames(buffer); n != 2 || err != nil || !slices.Equal(buffer[0], []float32{0.5, 0}) {
		t.Fatalf("voice read %d frames, PCM %v, error %v; want [0.5 0]", n, buffer[0], err)
	}
	if voice.Active() {
		t.Fatal("voice is active after the cut")
	}
	if n, err := other.ReadFrames(buffer); n != 2 || err != nil || !slices.Equal(buffer[0], []float32{0, 0}) {
		t.Fatalf("independent voice read %d frames, PCM %v, error %v; want silence", n, buffer[0], err)
	}
}
