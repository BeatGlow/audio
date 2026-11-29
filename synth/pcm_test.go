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
