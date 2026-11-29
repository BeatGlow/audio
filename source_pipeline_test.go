package audio_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

func TestPCMAdaptersConnectADecoderToADifferentSinkFormat(t *testing.T) {
	const (
		inputFrames  = 1024
		outputRate   = 96000
		outputFrames = 2 * inputFrames
	)
	input := make([]int32, inputFrames)
	for i := range input {
		input[i] = 8192
	}
	decoder, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(alacTestWAV([][]int32{input}, 16)), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })

	var output bytes.Buffer
	format := streamFormat(outputRate, audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}, audio.SignedPCM, 24)
	sink, err := audio.NewRawSink[int32](&output, format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	target := sink.PCMFormat()
	source, err := audio.SourceFromDecoder[float32](decoder, audio.Encoding{
		Kind: audio.FloatPCM,
		Bits: 32,
	})
	if err != nil {
		t.Fatal(err)
	}
	rated, err := audio.ResampleSource(source, target.RateHz)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := audio.MapChannels(rated, target.Layout, [][]float64{{1}, {0.5}})
	if err != nil {
		t.Fatal(err)
	}
	converted, err := audio.ConvertSource[int32](mapped, target.Encoding)
	if err != nil {
		t.Fatal(err)
	}
	mixer, err := audio.NewMixer(sink, converted)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := outputFrames * 2 * 3; output.Len() != want {
		t.Fatalf("wrote %d packed PCM bytes, want %d", output.Len(), want)
	}

	reader, err := audio.NewRawSource[int32](&output, format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	pcmFrames := audio.Buffer[int32]{make(audio.Samples[int32], outputFrames), make(audio.Samples[int32], outputFrames)}
	if n, err := reader.ReadFrames(pcmFrames); n != outputFrames || err != nil {
		t.Fatalf("read %d frames from sink output: %v", n, err)
	}
	last := outputFrames - 1
	const wantLeft, wantRight = 1 << 21, 1 << 20
	left, right := pcmFrames[0][last], pcmFrames[1][last]
	if left < wantLeft-1 || left > wantLeft+1 || right < wantRight-1 || right > wantRight+1 {
		t.Fatalf(
			"settled stereo sample = (%d, %d), want (%d, %d) within one PCM step",
			left,
			right,
			wantLeft,
			wantRight,
		)
	}
}

func TestPCMAdaptersReuseBuffersDuringStreaming(t *testing.T) {
	const frames = 256
	mono := streamFormat(48000, audio.Layout{audio.Mono}, audio.FloatPCM, 32)
	target := streamFormat(44117, audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}, audio.SignedPCM, 16)
	tone, err := synth.NewTone[float32](mono, 1000, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	rated, err := audio.ResampleSource(tone, target.RateHz)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := audio.MapChannels(rated, target.Layout, [][]float64{{1}, {1}})
	if err != nil {
		t.Fatal(err)
	}
	source, err := audio.ConvertSource[int16](mapped, target.Encoding)
	if err != nil {
		t.Fatal(err)
	}
	sink, err := audio.NewRawSink[int16](io.Discard, target, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[int16]{make(audio.Samples[int16], frames), make(audio.Samples[int16], frames)}
	allocations := testing.AllocsPerRun(50, func() {
		if n, err := source.ReadFrames(block); n != frames || err != nil {
			t.Fatalf("adapter read %d frames: %v", n, err)
		}
		if n, err := sink.WriteFrames(block); n != frames || err != nil {
			t.Fatalf("sink wrote %d frames: %v", n, err)
		}
	})
	if allocations != 0 {
		t.Fatalf("streaming allocated %.2f times per block, want zero", allocations)
	}
}
