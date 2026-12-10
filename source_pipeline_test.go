package audio_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"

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
	decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(pcmTestWAVE([][]int32{input}, 16)))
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
	rated, err := audio.ResampleSource(decoder, target.RateHz)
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

func TestDecodedSeekThroughConversionMappingAndResamplingMatchesContinuousPCM(t *testing.T) {
	input := make([]int32, 2000)
	for i := range input {
		input[i] = int32(i%317-158) * 64
	}
	data := pcmTestWAVE([][]int32{input}, 16)
	decoder, err := media.NewReader[int16](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	converted, err := audio.ConvertSource[float32](decoder, pcmF32)
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := audio.MapChannels(converted, audio.Layout{audio.FrontLeft, audio.FrontRight}, [][]float64{{1}, {0.5}})
	if err != nil {
		t.Fatal(err)
	}
	source, err := audio.ResampleSource(mapped, 96000)
	if err != nil {
		t.Fatal(err)
	}
	seeker, ok := source.(audio.FrameSeeker)
	if !ok {
		t.Fatal("the decoded source lost its exact seek through the adapters")
	}
	const start, frames = 2003, 37
	want := audio.Buffer[float32]{make([]float32, start+frames), make([]float32, start+frames)}
	if n, err := source.ReadFrames(want); n != start+frames || err != nil {
		t.Fatalf("continuous read = %d frames, %v", n, err)
	}
	if err := seeker.SeekFrame(start); err != nil {
		t.Fatal(err)
	}
	got := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
	if n, err := source.ReadFrames(got); n != frames || err != nil {
		t.Fatalf("seeked read = %d frames, %v", n, err)
	}
	for ch := range got {
		if !slices.Equal(got[ch], want[ch][start:]) {
			t.Fatalf("seeked channel %d differs from continuous playback", ch)
		}
	}
}

func pcmTestWAVE(pcm [][]int32, depth int) []byte {
	width := (depth + 7) / 8
	channels := len(pcm)
	stride := width * channels
	size := stride * len(pcm[0])
	wav := make([]byte, size+44)
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	le.PutUint32(wav[16:], 16)
	le.PutUint16(wav[20:], 1)
	le.PutUint16(wav[22:], uint16(channels))
	le.PutUint32(wav[24:], 48000)
	le.PutUint32(wav[28:], uint32(48000*stride))
	le.PutUint16(wav[32:], uint16(stride))
	le.PutUint16(wav[34:], uint16(width*8))
	copy(wav[36:], "data")
	le.PutUint32(wav[40:], uint32(size))
	pos := 44
	for i := range pcm[0] {
		for ch := range pcm {
			sample := uint32(pcm[ch][i]) << (width*8 - depth)
			for j := range width {
				wav[pos] = byte(sample >> (j * 8))
				pos++
			}
		}
	}
	return wav
}

func streamFormat(rate int, layout audio.Layout, kind audio.Kind, depth int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: kind,
			Bits: depth,
		},
	}
}
