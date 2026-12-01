package dsd_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd"
	dsdstream "github.com/BeatGlow/audio/codec/dsd/bitstream"
)

func TestDSFEncoderRatesAndExactBitCounts(t *testing.T) {
	tests := []struct {
		name       string
		codec      audio.EncoderSpec
		multiplier int
	}{
		{name: "DSD64", codec: dsd.DSD64{}, multiplier: 64},
		{name: "DSD128", codec: dsd.DSD128{}, multiplier: 128},
		{name: "DSD256", codec: dsd.DSD256{}, multiplier: 256},
		{name: "DSD512", codec: dsd.DSD512{}, multiplier: 512},
		{name: "DSD1024", codec: dsd.DSD1024{}, multiplier: 1024},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			format := audio.Format{
				RateHz: 44100, Layout: audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			}
			enc, err := audio.NewEncoder[int16](context.Background(), &output, test.codec, format,
				audio.WithEncodeFrameCount(1))
			if err != nil {
				t.Fatal(err)
			}
			if n, err := enc.WriteFrames(audio.Buffer[int16]{{1234}}); err != nil || n != 1 {
				t.Fatalf("WriteFrames() = %d, %v; want 1, nil", n, err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			data := output.Bytes()
			if got := binary.LittleEndian.Uint32(data[56:]); got != uint32(44100*test.multiplier) {
				t.Fatalf("DSF DSD rate = %d, want %d", got, 44100*test.multiplier)
			}
			if got := binary.LittleEndian.Uint64(data[64:]); got != uint64(test.multiplier) {
				t.Fatalf("DSF one-bit sample count = %d, want %d", got, test.multiplier)
			}
			if got, want := binary.LittleEndian.Uint64(data[12:]), uint64(92+4096); got != want {
				t.Fatalf("DSF file size = %d, want %d", got, want)
			}
		})
	}
}

func TestDSFEncoderAcceptsStandardPCMClockFamilies(t *testing.T) {
	for _, rate := range []int{
		32000, 44100, 48000, 64000, 88200, 96000, 128000, 176400,
		192000, 256000, 352800, 384000, 512000, 705600, 768000,
	} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			var output bytes.Buffer
			format := audio.Format{
				RateHz: rate, Layout: audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			}
			enc, err := audio.NewEncoder[int16](context.Background(), &output, dsd.DSD1024{}, format,
				audio.WithEncodeFrameCount(1))
			if err != nil {
				t.Fatal(err)
			}
			if n, err := enc.WriteFrames(audio.Buffer[int16]{{1}}); err != nil || n != 1 {
				t.Fatalf("WriteFrames() = %d, %v; want 1, nil", n, err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			clock := 2_822_400
			if clock%rate != 0 {
				clock = 3_072_000
			}
			want := uint64(clock * 16 / rate)
			if got := binary.LittleEndian.Uint64(output.Bytes()[64:]); got != want {
				t.Fatalf("DSF bit count = %d, want %d", got, want)
			}
		})
	}
}

func TestDSFEncoderPartialBlockAndChannelOrder(t *testing.T) {
	var output bytes.Buffer
	format := audio.Format{
		RateHz: 48000, Layout: audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	enc, err := audio.NewEncoder[float32](context.Background(), &output, dsd.DSD64{}, format,
		audio.WithEncodeFrameCount(3))
	if err != nil {
		t.Fatal(err)
	}
	input := audio.Buffer[float32]{{0.8, 0.8, 0.8}, {-0.8, -0.8, -0.8}}
	if n, err := enc.WriteFrames(input); err != nil || n != 3 {
		t.Fatalf("WriteFrames() = %d, %v; want 3, nil", n, err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	source, err := dsdstream.OpenDSD(context.Background(), bytes.NewReader(output.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	}()
	gotFormat := source.DSDFormat()
	if gotFormat.RateHz != 3_072_000 || gotFormat.SampleCount != 192 || !slices.Equal(gotFormat.Layout, audio.StereoLayout) {
		t.Fatalf("DSDFormat() = %+v, want 3.072 MHz stereo with 192 bits", gotFormat)
	}
	packed := make([]byte, 2*((gotFormat.SampleCount+7)/8))
	if _, err := io.ReadFull(source, packed); err != nil {
		t.Fatal(err)
	}
	leftOnes, rightOnes := 0, 0
	for i := 0; i < int(gotFormat.SampleCount+7)/8; i++ {
		leftOnes += bits.OnesCount8(packed[2*i])
		rightOnes += bits.OnesCount8(packed[2*i+1])
	}
	if leftOnes <= rightOnes {
		t.Fatalf("channel order or modulation reversed: left has %d one-bits, right has %d", leftOnes, rightOnes)
	}
}

func TestDSFEncoderPatchesUnknownLength(t *testing.T) {
	var output seekBuffer
	format := audio.Format{
		RateHz: 96000, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	enc, err := audio.NewEncoder[int16](context.Background(), &output, dsd.DSD128{}, format)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := enc.WriteFrames(audio.Buffer[int16]{{1, 2}}); err != nil || n != 2 {
		t.Fatalf("WriteFrames() = %d, %v; want 2, nil", n, err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint64(output.data[64:]); got != 128 {
		t.Fatalf("patched DSF sample count = %d, want 128", got)
	}
	source, err := dsdstream.OpenDSD(context.Background(), bytes.NewReader(output.data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	}()
	if got := source.DSDFormat().SampleCount; got != 128 {
		t.Fatalf("parsed sample count = %d, want 128", got)
	}
}

func TestDSFEncoderPreservesPCMLevel(t *testing.T) {
	const frameCount = 4410
	var output bytes.Buffer
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	enc, err := audio.NewEncoder[float32](context.Background(), &output, dsd.DSD64{}, format,
		audio.WithEncodeFrameCount(frameCount))
	if err != nil {
		t.Fatal(err)
	}
	input := make([]float32, frameCount)
	for i := range input {
		input[i] = 0.4
	}
	if n, err := enc.WriteFrames(audio.Buffer[float32]{input}); err != nil || n != frameCount {
		t.Fatalf("WriteFrames() = %d, %v; want %d, nil", n, err, frameCount)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := dsdstream.OpenDSD(context.Background(), bytes.NewReader(output.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := dsdstream.DecodeDSD[float32](context.Background(), source, 44100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	}()
	decoded := make([]float32, frameCount)
	n, err := decoder.ReadFrames(audio.Buffer[float32]{decoded})
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n < 1000 {
		t.Fatalf("decoded %d frames; want at least 1000", n)
	}
	var total float64
	for _, sample := range decoded[100 : n-100] {
		total += float64(sample)
	}
	mean := total / float64(n-200)
	if mean < 0.3 || mean > 0.5 {
		t.Fatalf("decoded DC level = %.3f, want approximately 0.4", mean)
	}
}

func TestDSFEncoderPreservesToneEnergy(t *testing.T) {
	const frameCount = 8820
	var output bytes.Buffer
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	enc, err := audio.NewEncoder[float32](context.Background(), &output, dsd.DSD64{}, format,
		audio.WithEncodeFrameCount(frameCount))
	if err != nil {
		t.Fatal(err)
	}
	input := make([]float32, frameCount)
	for i := range input {
		input[i] = float32(0.5 * math.Sin(2*math.Pi*1000*float64(i)/44100))
	}
	if n, err := enc.WriteFrames(audio.Buffer[float32]{input}); err != nil || n != frameCount {
		t.Fatalf("WriteFrames() = %d, %v; want %d, nil", n, err, frameCount)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := dsdstream.OpenDSD(context.Background(), bytes.NewReader(output.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := dsdstream.DecodeDSD[float32](context.Background(), source, 44100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := decoder.Close(); err != nil {
			t.Error(err)
		}
	}()
	decoded := make([]float32, frameCount)
	n, err := decoder.ReadFrames(audio.Buffer[float32]{decoded})
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if n < 1000 {
		t.Fatalf("decoded %d frames; want at least 1000", n)
	}
	var inputEnergy, outputEnergy float64
	for i := 100; i < n-100; i++ {
		inputEnergy += float64(input[i] * input[i])
		outputEnergy += float64(decoded[i] * decoded[i])
	}
	ratio := math.Sqrt(outputEnergy / inputEnergy)
	if ratio < 0.8 || ratio > 1.2 {
		t.Fatalf("decoded tone energy ratio = %.3f, want between 0.8 and 1.2", ratio)
	}
}

type seekBuffer struct {
	data []byte
	pos  int64
}

func (b *seekBuffer) Write(data []byte) (int, error) {
	end := b.pos + int64(len(data))
	if end > int64(len(b.data)) {
		b.data = append(b.data, make([]byte, end-int64(len(b.data)))...)
	}
	copy(b.data[b.pos:end], data)
	b.pos = end
	return len(data), nil
}

func (b *seekBuffer) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = b.pos + offset
	case io.SeekEnd:
		next = int64(len(b.data)) + offset
	default:
		return 0, io.ErrUnexpectedEOF
	}
	if next < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	b.pos = next
	return next, nil
}
