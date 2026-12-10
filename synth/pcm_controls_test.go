package synth_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

func trackerVoice(t *testing.T, samples []float32, format audio.Format, mixer synth.PCMMixer, law ...synth.PCMPanLaw) (*synth.PCMInstrument[float32, float32], synth.Voice[float32]) {
	t.Helper()
	clip := testClipFormat(48000)
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{samples}, Format: clip, RootHz: 440,
		Loop:  &synth.SampleLoop{EndFrame: int64(len(samples))},
		Mixer: mixer, TrackerMono: len(format.Layout) == 1,
		PanLaw: append(law, synth.PCMLinearBalance)[0],
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	return instrument, voice
}

func constant(n int, level float32) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = level
	}
	return s
}

var unitStep = synth.Pitch{Kind: synth.PitchSampleStep, Value: 1}

// Surround reverses the phase of the right channel, as its documentation
// says, and turning it off restores it; the left channel is untouched.
func TestPCMSurroundInvertsTheRightChannel(t *testing.T) {
	stereo := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	render := func(surround bool) audio.Buffer[float32] {
		_, voice := trackerVoice(t, constant(64, .5), stereo, synth.PCMLinear)
		requireSchedule(t, voice, synth.TriggerAt(0, unitStep, 1, 0))
		if surround {
			requireSchedule(t, voice, synth.VoiceEvent{Frame: 0, Control: synth.PCMSurround{Enabled: true}})
			requireSchedule(t, voice, synth.VoiceEvent{Frame: 100, Control: synth.PCMSurround{}})
		}
		buf := audio.NewBuffer[float32](2, 200)
		if _, err := voice.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		return buf
	}
	plain, surround := render(false), render(true)
	for i := range 200 {
		right := plain[1][i]
		if i < 100 {
			right = -right
		}
		if plain[1][i] == 0 || surround[0][i] != plain[0][i] || surround[1][i] != right {
			t.Fatalf("frame %d: surround %g, %g; plain %g, %g", i, surround[0][i], surround[1][i], plain[0][i], plain[1][i])
		}
	}
}

// Resetting the Impulse Tracker mix restarts the gain ramp from zero and
// keeps the playback position: once the ramp settles again, the voice plays
// the same source frames as one that was never reset.
func TestPCMTrackerResetMixKeepsThePosition(t *testing.T) {
	ramp := make([]float32, 8192)
	for i := range ramp {
		ramp[i] = float32(i+1) / 8192
	}
	render := func(reset bool) []float32 {
		_, voice := trackerVoice(t, ramp, testClipFormat(48000), synth.PCMImpulseTracker)
		requireSchedule(t, voice, synth.TriggerAt(0, unitStep, 1, 0))
		if reset {
			requireSchedule(t, voice, synth.VoiceEvent{Frame: 2000, Control: synth.PCMTrackerResetMix{}})
		}
		out := make([]float32, 6000)
		requirePCM(t, voice, out)
		return out
	}
	plain, reset := render(false), render(true)
	if plain[2000] == 0 || reset[2000] != 0 {
		t.Fatalf("frame 2000: reset %g, plain %g; want a ramp from zero", reset[2000], plain[2000])
	}
	// The ramp closes 1/256 of the gap per frame: after 3000 frames the gap
	// is below (255/256)^3000, about 1e-5 of the gain.
	if d := math.Abs(float64(reset[5000] - plain[5000])); d > 1e-4 {
		t.Fatalf("frame 5000: reset %g, plain %g", reset[5000], plain[5000])
	}
}

// A clip swap starts the new clip at source frame zero and keeps the
// settled gain ramp, so the first swapped frame already plays at full gain.
func TestSwapTrackerClipAtStartsTheNewClip(t *testing.T) {
	mono := testClipFormat(48000)
	steps := make([]float32, 512)
	for i := range steps {
		steps[i] = float32(i+1) / 1024
	}
	_, voice := trackerVoice(t, constant(64, .25), mono, synth.PCMImpulseTracker)
	next, _ := trackerVoice(t, steps, mono, synth.PCMImpulseTracker)
	const at = 4000
	requireSchedule(t, voice, synth.TriggerAt(0, unitStep, 1, 0))
	requireSchedule(t, voice, next.SwapTrackerClipAt(at, true))
	out := make([]float32, at+256)
	requirePCM(t, voice, out)
	gain := float64(out[at-1]) / .25
	if gain == 0 {
		t.Fatal("voice is silent before the swap")
	}
	for k := range 256 {
		want := gain * float64(steps[k])
		if math.Abs(float64(out[at+k])-want) > 1e-4 {
			t.Fatalf("frame %d is %g, want %g", at+k, out[at+k], want)
		}
	}
}

// SetPan applies the documented pan laws to a centered mono clip: linear
// balance keeps the favored side at unity and scales the other by 1-|pan|;
// the square-root law gives sqrt((1-pan)/2) and sqrt((1+pan)/2), constant
// power.
func TestPCMSetPanGains(t *testing.T) {
	stereo := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	for _, tc := range []struct {
		law         synth.PCMPanLaw
		pan         float64
		left, right float64
	}{
		{synth.PCMLinearBalance, -1, 1, 0},
		{synth.PCMLinearBalance, -0.5, 1, 0.5},
		{synth.PCMLinearBalance, 0, 1, 1},
		{synth.PCMLinearBalance, 0.25, 0.75, 1},
		{synth.PCMLinearBalance, 1, 0, 1},
		{synth.PCMSquareRootPan, -1, 1, 0},
		{synth.PCMSquareRootPan, -0.5, math.Sqrt(0.75), math.Sqrt(0.25)},
		{synth.PCMSquareRootPan, 0, math.Sqrt(0.5), math.Sqrt(0.5)},
		{synth.PCMSquareRootPan, 1, 0, 1},
	} {
		_, voice := trackerVoice(t, constant(64, .5), stereo, synth.PCMLinear, tc.law)
		requireSchedule(t, voice, synth.TriggerAt(0, unitStep, 1, 0))
		requireSchedule(t, voice, synth.SetPanAt(10, tc.pan))
		buf := audio.NewBuffer[float32](2, 20)
		if _, err := voice.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		if l, r := float64(buf[0][15]), float64(buf[1][15]); math.Abs(l-.5*tc.left) > 1e-6 || math.Abs(r-.5*tc.right) > 1e-6 {
			t.Errorf("law %d pan %g: left %g, right %g; want %g, %g", tc.law, tc.pan, l, r, .5*tc.left, .5*tc.right)
		}
	}
}
