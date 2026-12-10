package synth_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/opl"
)

// These benchmarks time the integer output loops of the tone and the voices,
// which round every sample to its PCM code.

const roundBenchFrames = 4800

func benchmarkSource(b *testing.B, v audio.Source[int16], channels int) {
	b.Helper()
	buf := audio.NewBuffer[int16](channels, roundBenchFrames)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := v.ReadFrames(buf); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/roundBenchFrames, "ns/frame")
}

func BenchmarkToneInt16(b *testing.B) {
	format := audio.Format{RateHz: synthRate, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	tone, err := synth.NewTone[int16](format, 440, 0.5)
	if err != nil {
		b.Fatal(err)
	}
	benchmarkSource(b, tone, 1)
}

func BenchmarkSineVoiceInt16(b *testing.B) {
	v, err := synth.Sine[int16]{}.NewVoice(synthFormat[int16](audio.SignedPCM, 16))
	if err != nil {
		b.Fatal(err)
	}
	if err := v.Schedule(synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchHz, Value: 440}, 0.5, 0)); err != nil {
		b.Fatal(err)
	}
	benchmarkSource(b, v, 2)
}

func BenchmarkOPLVoiceInt16(b *testing.B) {
	format := audio.Format{RateHz: 49716, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	v, err := synth.OPL[int16]{Variant: opl.YM3812}.NewVoice(format)
	if err != nil {
		b.Fatal(err)
	}
	for _, r := range []synth.OPLWrite{
		{Address: 0x20, Value: 0x21}, {Address: 0x23, Value: 0x21},
		{Address: 0x40, Value: 0x10}, {Address: 0x43, Value: 0x00},
		{Address: 0x60, Value: 0xF0}, {Address: 0x63, Value: 0xF0},
		{Address: 0x80, Value: 0x07}, {Address: 0x83, Value: 0x07},
		{Address: 0xA0, Value: 0x98}, {Address: 0xB0, Value: 0x31},
	} {
		if err := v.Schedule(synth.VoiceEvent{Control: r}); err != nil {
			b.Fatal(err)
		}
	}
	if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: 1}}); err != nil {
		b.Fatal(err)
	}
	benchmarkSource(b, v, 2)
}

func BenchmarkPCMVoiceInt16(b *testing.B) {
	clip := make([]float32, 1024)
	for i := range clip {
		clip[i] = float32(math.Sin(2 * math.Pi * float64(i) / float64(len(clip))))
	}
	clipFormat := audio.Format{RateHz: synthRate, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	instrument, err := synth.NewPCMInstrument[int16](synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{clip},
		Format:  clipFormat,
		RootHz:  synthRate / float64(len(clip)),
		Loop:    &synth.SampleLoop{StartFrame: 0, EndFrame: int64(len(clip))},
	})
	if err != nil {
		b.Fatal(err)
	}
	v, err := instrument.NewVoice(synthFormat[int16](audio.SignedPCM, 16))
	if err != nil {
		b.Fatal(err)
	}
	if err := v.Schedule(synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchHz, Value: 440}, 0.5, 0)); err != nil {
		b.Fatal(err)
	}
	benchmarkSource(b, v, 2)
}
