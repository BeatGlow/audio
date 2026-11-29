package synth_test

import (
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestPCMSampleLoopsKeepTheirOrderAcrossReadBoundaries(t *testing.T) {
	format := testClipFormat(8)
	release, err := synth.NewADSR(0, 0, 1, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		loop, sustain *synth.SampleLoop
		envelope      synth.Envelope
		events        []synth.VoiceEvent
		want          []float32
	}{
		{name: "one shot with a live pitch change",
			events: []synth.VoiceEvent{synth.SetPitchAt(2, synth.Pitch{
				Kind:  synth.PitchSampleStep,
				Value: 0.5,
			})},
			want: []float32{.125, .25, .375, .4375, .5, .5625, .625, .625, 0}},
		{name: "forward loop",
			loop: &synth.SampleLoop{
				StartFrame: 1,
				EndFrame:   4,
				Mode:       synth.LoopForward,
			},
			want: []float32{.125, .25, .375, .5, .25, .375, .5, .25}},
		{name: "ping-pong turns without repeating endpoints",
			loop: &synth.SampleLoop{
				StartFrame: 1,
				EndFrame:   4,
				Mode:       synth.LoopPingPong,
			},
			want: []float32{.125, .25, .375, .5, .375, .25, .375, .5}},
		{
			name: "sustain loop exits during the release tail",
			sustain: &synth.SampleLoop{
				StartFrame: 1,
				EndFrame:   3,
				Mode:       synth.LoopForward,
			},
			envelope: release,
			events:   []synth.VoiceEvent{synth.ReleaseAt(5)},
			want:     []float32{.125, .25, .375, .25, .375, .25, .28125, .25, .15625, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clip := []float32{.125, .25, .375, .5, .625}
			instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
				Samples:     audio.Buffer[float32]{clip},
				Format:      format,
				RootHz:      2,
				Loop:        tc.loop,
				SustainLoop: tc.sustain,
				Envelope:    tc.envelope,
			})
			if err != nil {
				t.Fatal(err)
			}
			clear(clip)
			for _, size := range []int{len(tc.want), 3} {
				voice, err := instrument.NewVoice(format)
				if err != nil {
					t.Fatal(err)
				}
				requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{
					Kind:  synth.PitchHz,
					Value: 2,
				}, 1, 0))
				for _, event := range tc.events {
					requireSchedule(t, voice, event)
				}
				got := make([]float32, len(tc.want))
				for start := 0; start < len(got); start += size {
					requirePCM(t, voice, got[start:min(len(got), start+size)])
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("block %d: PCM %v, want %v", size, got, tc.want)
				}
			}
		})
	}
}

func TestADSRReleaseStartsAtAttackLevelAtVoiceOutputRate(t *testing.T) {
	envelope, err := synth.NewADSR(time.Second, 0, 1, 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples:  audio.Buffer[float32]{{1, 1}},
		Format:   testClipFormat(4),
		RootHz:   2,
		Envelope: envelope,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(testClipFormat(8))
	if err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, voice, synth.TriggerAt(1, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}, 1, 0))
	requireSchedule(t, voice, synth.ReleaseAt(3))
	got := make([]float32, 8)
	requirePCM(t, voice, got)
	want := []float32{0, 0, .125, .25, .1875, .125, .0625, 0}
	if !slices.Equal(got, want) || voice.Active() {
		t.Fatalf("PCM %v, active %t; want %v and an idle voice", got, voice.Active(), want)
	}
}

func TestPCMTrackerCutRetiresTheVoiceAtTheTickEnd(t *testing.T) {
	format := testClipFormat(48000)
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{{.8, .8, .8, .8}},
		Format:  format, RootHz: 440, Loop: &synth.SampleLoop{EndFrame: 4},
		Mixer: synth.PCMImpulseTracker, TrackerMono: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	const cut, end = 900, 1024
	requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchSampleStep, Value: 1}, 1, 0))
	requireSchedule(t, voice, synth.VoiceEvent{Frame: cut, Control: synth.PCMTrackerCut{}})
	if err := voice.(synth.TickVoice[float32]).ScheduleTick(0, end); err != nil {
		t.Fatal(err)
	}
	got := make([]float32, end+16)
	requirePCM(t, voice, got)
	if got[end-1] == 0 || got[end] != 0 || voice.Active() {
		t.Fatalf("cut tail samples across the tick boundary %g, %g, active %t", got[end-1], got[end], voice.Active())
	}
}

func TestPCMTrackerFilterKeepsHistoryBeforeItsFirstCutoff(t *testing.T) {
	format := testClipFormat(48000)
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{{.5, .5, .5, .5}},
		Format:  format, RootHz: 440, Loop: &synth.SampleLoop{EndFrame: 4},
		Mixer: synth.PCMImpulseTracker, TrackerMono: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	const cutoffFrame = 4096
	requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchSampleStep, Value: 1}, 1, 0))
	requireSchedule(t, voice, synth.VoiceEvent{
		Frame: cutoffFrame, Control: synth.PCMFilter{Cutoff: 32, Resonance: 14, Envelope: 255},
	})
	got := make([]float32, cutoffFrame+32)
	requirePCM(t, voice, got)
	if got[cutoffFrame-1] == 0 {
		t.Fatal("constant source did not sound before the cutoff change")
	}
	for frame := cutoffFrame; frame < len(got); frame++ {
		difference := got[frame] - got[cutoffFrame-1]
		if max(difference, -difference) > 2.0/32768 {
			t.Fatalf("constant source changed from %g to %g at frame %d when filtering started", got[cutoffFrame-1], got[frame], frame)
		}
	}
}

func TestPCMVoiceAppliesTickEnvelopesAfterSameFrameControls(t *testing.T) {
	format := testClipFormat(8)
	curve := synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: 1,
		}, {
			Tick:  1,
			Value: .5,
		}, {
			Tick:  2,
			Value: 0,
		}},
		Sustain: &synth.EnvelopeLoop{
			StartTick: 1,
			EndTick:   1,
		},
	}
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples:  audio.Buffer[float32]{{1}},
		Format:   format,
		RootHz:   2,
		Envelope: curve,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	ticks, ok := voice.(synth.TickVoice[float32])
	if !ok {
		t.Fatal("PCM voice does not accept ticks")
	}
	for _, interval := range [][2]int64{{0, 2}, {2, 5}, {5, 6}, {6, 8}} {
		if err := ticks.ScheduleTick(interval[0], interval[1]); err != nil {
			t.Fatal(err)
		}
	}
	requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}, 1, 0))
	requireSchedule(t, voice, synth.ReleaseAt(6))
	got := make([]float32, 8)
	requirePCM(t, voice, got[:3])
	requirePCM(t, voice, got[3:])
	want := []float32{1, 1, .5, .5, .5, .5, 0, 0}
	if !slices.Equal(got, want) || voice.Active() {
		t.Fatalf("PCM %v, active %t; want %v and an idle voice", got, voice.Active(), want)
	}
}

func TestPCMPitchAndPanEnvelopesUseNegotiatedOutputRate(t *testing.T) {
	format := testClipFormat(8)
	instrument, err := synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{{0, .25, .5, .75, 1}},
		Format:  format,
		RootHz:  2,
		PanEnvelope: synth.PointEnvelope{Points: []synth.EnvelopePoint{{Value: -1}, {
			Tick:  1,
			Value: 1,
		}}},
		PitchEnvelope: synth.PointEnvelope{Points: []synth.EnvelopePoint{{Value: 0}, {
			Tick:  1,
			Value: 12,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	format.RateHz = 16
	format.Layout = audio.Layout{
		audio.FrontRight,
		audio.FrontLeft,
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		t.Fatal(err)
	}
	ticks, ok := voice.(synth.TickVoice[float32])
	if !ok {
		t.Fatal("PCM voice does not accept ticks")
	}
	for _, interval := range [][2]int64{{0, 2}, {2, 4}} {
		if err := ticks.ScheduleTick(interval[0], interval[1]); err != nil {
			t.Fatal(err)
		}
	}
	requireSchedule(t, voice, synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 2,
	}, 1, 1))
	right, left := make([]float32, 4), make([]float32, 4)
	n, err := voice.ReadFrames(audio.Buffer[float32]{right, left})
	if n != 4 || err != nil || !slices.Equal(left, []float32{.25, .375, 0, 0}) ||
		!slices.Equal(right, []float32{0, 0, .5, .75}) {
		t.Fatalf("read %d with %v; left %v and right %v", n, err, left, right)
	}
}

func testClipFormat(rate int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
}

func requireSchedule(t *testing.T, voice synth.Voice[float32], event synth.VoiceEvent) {
	t.Helper()
	if err := voice.Schedule(event); err != nil {
		t.Fatal(err)
	}
}

func requirePCM(t *testing.T, voice synth.Voice[float32], dst []float32) {
	t.Helper()
	if n, err := voice.ReadFrames(audio.Buffer[float32]{dst}); n != len(dst) || err != nil {
		t.Fatalf("read %d frames with %v, want %d", n, err, len(dst))
	}
}

// NewVoice gives each note its own playback state.
func ExampleInstrument() {
	var instrument synth.Instrument[float64] = synth.Sine[float64]{}
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	first, err := instrument.NewVoice(format)
	if err != nil {
		panic(err)
	}
	second, err := instrument.NewVoice(format)
	if err != nil {
		panic(err)
	}
	if err := first.Schedule(synth.TriggerAt(
		0,
		synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 2000,
		},
		0.5,
		0,
	)); err != nil {
		panic(err)
	}
	frames := audio.Buffer[float64]{{0, 0}}
	n, err := first.ReadFrames(frames)
	if err != nil || n != 2 || frames[0][1] <= 0 || !first.Active() || second.Active() {
		panic("expected an audible note in the first voice only")
	}

	// Output:
}

func ExampleVoice() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	voice, err := (synth.Sine[float64]{}).NewVoice(format)
	if err != nil {
		panic(err)
	}
	if err := voice.Schedule(synth.TriggerAt(
		2,
		synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 2000,
		},
		0.5,
		0,
	)); err != nil {
		panic(err)
	}

	// The queued trigger leaves the first two frames silent.
	dst := audio.Buffer[float64]{{0, 0, 0, 0}}
	if n, err := voice.ReadFrames(dst); err != nil || n != 4 ||
		dst[0][0] != 0 || dst[0][1] != 0 || dst[0][3] <= 0 {
		panic("expected the note to start at frame two")
	}

	// Output:
}

func ExampleControl() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	voice, err := (synth.Sine[float64]{}).NewVoice(format)
	if err != nil {
		panic(err)
	}
	if err := voice.Schedule(synth.TriggerAt(
		0,
		synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 2000,
		},
		0.5,
		0,
	)); err != nil {
		panic(err)
	}

	// Queue the control by value on the voice's output timeline.
	var cut synth.Control = synth.Cut{}
	if err := voice.Schedule(synth.VoiceEvent{
		Frame:   2,
		Control: cut,
	}); err != nil {
		panic(err)
	}
	dst := audio.Buffer[float64]{{0, 0, 0, 0}}
	if n, err := voice.ReadFrames(dst); err != nil || n != 4 || dst[0][1] <= 0 || dst[0][3] != 0 {
		panic("expected sound before the cut and silence after it")
	}

	// Output:
}

func ExampleEnvelope() {
	var envelope synth.Envelope = synth.ADSR{Sustain: 0.5}
	first, err := envelope.NewState(48000)
	if err != nil {
		panic(err)
	}
	second, err := envelope.NewState(48000)
	if err != nil {
		panic(err)
	}

	// Evaluating one note leaves the other state idle.
	first.NoteOn(0)
	var active, idle [1]float64
	first.FillValues(0, active[:])
	second.FillValues(0, idle[:])
	if active[0] != 0.5 || idle[0] != 0 {
		panic("expected independent envelope states")
	}

	// Output:
}

func ExampleEnvelopeState() {
	envelope := synth.ADSR{
		Attack:  time.Second,
		Sustain: 1,
	}
	state, err := envelope.NewState(4)
	if err != nil {
		panic(err)
	}

	// Fill a window on the voice's output timeline, starting at frame 10.
	state.NoteOn(10)
	var levels [3]float64
	state.FillValues(10, levels[:])
	if levels != [3]float64{0, 0.25, 0.5} {
		panic("expected a linear attack")
	}

	// Output:
}

func ExampleFiniteEnvelopeState() {
	state, err := (synth.ADSR{
		Sustain: 1,
		Release: time.Second,
	}).NewState(4)
	if err != nil {
		panic(err)
	}
	state.NoteOn(0)
	state.NoteOff(2)

	// A released ADSR can report when the voice can be retired.
	finite, ok := state.(synth.FiniteEnvelopeState)
	if !ok || finite.Finished(5) || !finite.Finished(6) {
		panic("expected a four-frame release")
	}

	// Output:
}

func ExampleTickEnvelopeState() {
	envelope := synth.PointEnvelope{
		Points: []synth.EnvelopePoint{
			{
				Tick:  0,
				Value: 0.5,
			},
			{
				Tick:  1,
				Value: 0.25,
			},
		},
	}
	state, err := envelope.NewState(48000)
	if err != nil {
		panic(err)
	}
	ticked, ok := state.(synth.TickEnvelopeState)
	if !ok {
		panic("expected a tick-based envelope")
	}

	// Start the note before advancing its first tick.
	ticked.NoteOn(0)
	ticked.AdvanceTick(0, 2)
	var levels [4]float64
	ticked.FillValues(0, levels[:2])
	ticked.AdvanceTick(2, 4)
	ticked.FillValues(2, levels[2:])
	if levels != [4]float64{0.5, 0.5, 0.25, 0.25} {
		panic("expected each tick to hold its level")
	}

	// Output:
}

func ExampleTickVoice() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	instrument, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{{1, 1, 1, 1}},
		Format:  format,
		RootHz:  440,
		Envelope: synth.PointEnvelope{
			Points: []synth.EnvelopePoint{
				{
					Tick:  0,
					Value: 0.5,
				},
				{
					Tick:  1,
					Value: 0.25,
				},
			},
		},
	})
	if err != nil {
		panic(err)
	}
	voice, err := instrument.NewVoice(format)
	if err != nil {
		panic(err)
	}
	ticked, ok := voice.(synth.TickVoice[float64])
	if !ok {
		panic("expected a voice with tick scheduling")
	}
	if err := ticked.Schedule(synth.TriggerAt(
		0,
		synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: 1,
		},
		1,
		0,
	)); err != nil {
		panic(err)
	}

	// Schedule consecutive half-open ticks on the voice's output timeline.
	for start := int64(0); start < 4; start += 2 {
		if err := ticked.ScheduleTick(start, start+2); err != nil {
			panic(err)
		}
	}
	var frames [4]float64
	if n, err := ticked.ReadFrames(audio.Buffer[float64]{frames[:]}); err != nil || n != 4 ||
		frames != [4]float64{0.5, 0.5, 0.25, 0.25} {
		panic("expected a separate level for each tick")
	}

	// Output:
}
