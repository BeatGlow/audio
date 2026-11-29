package synth_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestFMVoiceAddsSidebandsAroundTheCarrier(t *testing.T) {
	const rate = 16000
	format := audio.Format{
		RateHz: rate,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	for _, tc := range []struct {
		name    string
		index   float64
		minimum float64
		maximum float64
	}{
		{
			name:    "carrier only",
			index:   0,
			maximum: .00001,
		},
		{
			name:    "phase modulation",
			index:   .85,
			minimum: .30,
			maximum: .43,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instrument := synth.FM[float64]{
				CarrierRatio:    2,
				ModulatorRatio:  3,
				ModulationIndex: tc.index,
			}
			voice, err := instrument.NewVoice(format)
			if err != nil {
				t.Fatal(err)
			}
			event := synth.TriggerAt(0, synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 250,
			}, 1, 0)
			if err := voice.Schedule(event); err != nil {
				t.Fatal(err)
			}
			frames := make([]float64, 1024)
			if n, err := voice.ReadFrames(audio.Buffer[float64]{frames}); n != len(frames) || err != nil {
				t.Fatalf("read %d frames with %v", n, err)
			}
			carrier := spectralAmplitude(frames, 500, rate)
			if carrier < .8 {
				t.Errorf("carrier amplitude = %g, want at least .8", carrier)
			}
			for _, freq := range []float64{250, 1250} {
				level := spectralAmplitude(frames, freq, rate)
				if level < tc.minimum || level > tc.maximum {
					t.Errorf("sideband %g Hz amplitude = %g, want [%g, %g]",
						freq, level, tc.minimum, tc.maximum)
				}
			}
		})
	}
}

func TestFMVoicePreservesPitchPhaseAndFadesItsStereoRelease(t *testing.T) {
	const rate, frameCount = 8000, 47
	format := audio.Format{
		RateHz: rate,
		Layout: audio.Layout{
			audio.FrontRight,
			audio.FrontLeft,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	const gain, index = .8, .65
	instrument := synth.FM[float64]{
		CarrierRatio:    1,
		ModulatorRatio:  2,
		ModulationIndex: index,
		Envelope: synth.ADSR{
			Sustain: 1,
			Release: time.Millisecond,
		},
	}
	var saved audio.Buffer[float64]
	for _, size := range []int{1, 7, frameCount} {
		voice, err := instrument.NewVoice(format)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range []synth.VoiceEvent{
			synth.SetPanAt(5, -1),
			synth.TriggerAt(5, synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 125,
			}, gain, 0),
			synth.SetPanAt(17, 1),
			synth.SetPitchAt(21, synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 250,
			}),
			synth.ReleaseAt(24),
			synth.RetriggerAt(28, 0, true),
			synth.ReleaseAt(35),
		} {
			if err := voice.Schedule(event); err != nil {
				t.Fatal(err)
			}
		}
		frames := audio.Buffer[float64]{make([]float64, frameCount), make([]float64, frameCount)}
		for first := 0; first < frameCount; {
			end := min(first+size, frameCount)
			n, err := voice.ReadFrames(audio.Buffer[float64]{frames[0][first:end], frames[1][first:end]})
			if n != end-first || err != nil {
				t.Fatalf("size %d: read %d frames with %v", size, n, err)
			}
			first = end
		}
		if voice.Active() {
			t.Fatalf("size %d: voice is still active after the envelope tail", size)
		}
		if saved != nil && (!slices.Equal(saved[0], frames[0]) || !slices.Equal(saved[1], frames[1])) {
			t.Fatalf("size %d: PCM differs from one-frame reads", size)
		}
		saved = frames
	}

	right, left := saved[0], saved[1]
	if left[6] <= 0 || right[6] != 0 || left[18] != 0 || right[18] <= 0 {
		t.Fatal("FM note did not follow the panning controls in device channel order")
	}
	if math.Abs(right[21]-gain) > 1e-12 || right[28] != 0 {
		t.Fatalf("pitch change or retrigger reset the wrong phase: %g, %g", right[21], right[28])
	}
	phase := 2 * math.Pi * 250 / rate
	wantRetrigger := gain * math.Sin(phase+index*math.Sin(2*phase))
	if math.Abs(right[29]-wantRetrigger) > 1e-12 {
		t.Fatalf("retrigger after release produced %g, want %g", right[29], wantRetrigger)
	}
	for frame := 35; frame < 43; frame++ {
		phase := float64(frame-28) * phase
		release := 1 - float64(frame-35)/8
		want := release * gain * math.Sin(phase+index*math.Sin(2*phase))
		if math.Abs(right[frame]-want) > 1e-12 {
			t.Fatalf("release frame %d = %g, want %g", frame, right[frame], want)
		}
	}
	for frame := 43; frame < frameCount; frame++ {
		if right[frame] != 0 || left[frame] != 0 {
			t.Fatalf("nonzero PCM after release at frame %d", frame)
		}
	}
}

func TestFMVoiceAdvancesTheTickEnvelopeAfterNoteControls(t *testing.T) {
	const rate = 8
	format := audio.Format{
		RateHz: rate,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 16,
		},
	}
	instrument := synth.FM[int16]{
		CarrierRatio:   1,
		ModulatorRatio: 1,
		Envelope: synth.PointEnvelope{
			Points: []synth.EnvelopePoint{{
				Tick:  0,
				Value: 1,
			}, {
				Tick:  1,
				Value: .5,
			}, {Tick: 2}},
			Sustain: &synth.EnvelopeLoop{
				StartTick: 1,
				EndTick:   1,
			},
		},
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	ticks, ok := voice.(synth.TickVoice[int16])
	if !ok {
		t.Fatal("FM voice cannot schedule tick envelopes")
	}
	for _, interval := range [][2]int64{{0, 2}, {2, 4}, {4, 6}} {
		if err := ticks.ScheduleTick(interval[0], interval[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := voice.Schedule(synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}, 1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := voice.Schedule(synth.ReleaseAt(4)); err != nil {
		t.Fatal(err)
	}
	frames := make([]int16, 6)
	n, err := voice.ReadFrames(audio.Buffer[int16]{frames})
	want := []int16{0, 32767, 0, -16384, 0, 0}
	if n != len(frames) || err != nil || !slices.Equal(frames, want) || voice.Active() {
		t.Fatalf("rendered %d with %v, PCM %v and active %t, want %v and inactive",
			n, err, frames, voice.Active(), want)
	}
}

func spectralAmplitude(frames []float64, freq float64, rate int) float64 {
	step := 2 * math.Pi * freq / float64(rate)
	var real, imaginary float64
	for i, sample := range frames {
		sine, cosine := math.Sincos(float64(i) * step)
		real += sample * cosine
		imaginary += sample * sine
	}
	return 2 * math.Hypot(real, imaginary) / float64(len(frames))
}
