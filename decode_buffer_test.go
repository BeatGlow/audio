package audio_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/wave"
)

func TestDecoderWritesIntoSuppliedPlanesAndKeepsUnreadFrames(t *testing.T) {
	left, right := []int32{17, 19, 23, 29, 31}, []int32{-17, -19, -23, -29, -31}
	input := alacTestWAV([][]int32{left, right}, 16)
	for _, dst := range []audio.Block[int32]{{{0, 0}}, {{0}, {0, 0}}, {{}, {}}, {}} {
		if _, err := audio.NewDecoder(bytes.NewReader(input), dst); !errors.Is(err, audio.ErrFormat) {
			t.Fatalf("invalid destination %v returned %v", dst, err)
		}
	}
	dst := audio.Block[int32]{make([]int32, 2), make([]int32, 2)}
	d, err := audio.NewDecoder(bytes.NewReader(input), dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, start := range []int{0, 2, 4} {
		block, err := d.NextBlock()
		end := min(start+2, len(left))
		if err != nil || block.Frames() != end-start {
			t.Fatalf("frame %d returned %d frames, error %v", start, block.Frames(), err)
		}
		if &block[0][0] != &dst[0][0] || &block[1][0] != &dst[1][0] ||
			!slices.Equal(block[0], left[start:end]) || !slices.Equal(block[1], right[start:end]) {
			t.Fatalf("frame %d returned %v in the supplied planes", start, block)
		}
	}
	if _, err := d.NextBlock(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of input returned %v", err)
	}
	if err := d.(audio.FrameSeeker).SeekFrame(1); err != nil {
		t.Fatal(err)
	}
	block, err := d.NextBlock()
	if err != nil || !slices.Equal(block[0], left[1:3]) {
		t.Fatalf("read after seek returned %v, %v", block, err)
	}
}

func TestDecoderNegotiatesRateAndBlockEncodingSeparately(t *testing.T) {
	input := alacTestWAV([][]int32{{-32768, 0, 16384}}, 16)
	for _, tc := range []struct {
		name string
		opts []audio.DecodeOption
		want error
	}{
		{
			"resampling alone",
			[]audio.DecodeOption{audio.WithResampling()},
			audio.ErrFormat,
		},
		{
			"block conversion alone",
			[]audio.DecodeOption{audio.WithBlockConversion()},
			audio.ErrUnsupportedSampleRate,
		},
		{
			"both options",
			[]audio.DecodeOption{audio.WithResampling(), audio.WithBlockConversion()},
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := audio.NewDecoder[float32](
				bytes.NewReader(input),
				nil,
				append(tc.opts, audio.WithSampleRate(24000))...,
			)
			if !errors.Is(err, tc.want) {
				t.Fatalf("decode returned %v, want %v", err, tc.want)
			}
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = d.Close() })
			if f := d.PCMFormat(); f.RateHz != 24000 || f.Encoding != (audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			}) {
				t.Fatalf("resolved format = %+v", f)
			}
			if b, err := d.NextBlock(); err != nil || b.Frames() != 2 {
				t.Fatalf("resampled input returned %d frames, %v", b.Frames(), err)
			}
		})
	}
	d, err := audio.NewDecoder[int32](bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	block, err := d.NextBlock()
	if err != nil || len(block) != 1 || !slices.Equal(block[0], []int32{-32768, 0, 16384}) ||
		d.PCMFormat().Encoding.Bits != 16 {
		t.Fatalf("decoder-owned PCM = %v, format %+v, error %v", block, d.PCMFormat(), err)
	}
}
