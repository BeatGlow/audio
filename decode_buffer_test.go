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

func TestDecoderSharesOneCursorAcrossReadMethods(t *testing.T) {
	left, right := []int32{17, 19, 23, 29, 31}, []int32{-17, -19, -23, -29, -31}
	input := pcmTestWAVE([][]int32{left, right}, 16)
	d, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, dst := range []audio.Buffer[int32]{{{0, 0}}, {{0}, {0, 0}}, {}} {
		if _, err := d.ReadFrames(dst); !errors.Is(err, audio.ErrFormat) {
			t.Fatalf("invalid destination %v returned %v", dst, err)
		}
	}
	dst := audio.Buffer[int32]{make([]int32, 2), make([]int32, 2)}
	if n, err := d.ReadFrames(dst); err != nil || n != 2 ||
		!slices.Equal(dst[0], left[:2]) || !slices.Equal(dst[1], right[:2]) {
		t.Fatalf("read %d frames into %v, error %v", n, dst, err)
	}
	block, err := d.NextBlock()
	if err != nil || block.Frames() != 3 ||
		!slices.Equal(block[0], left[2:]) || !slices.Equal(block[1], right[2:]) {
		t.Fatalf("borrowed remaining PCM = %v, %v", block, err)
	}
	if _, err := d.NextBlock(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of input returned %v", err)
	}
	if err := d.(audio.FrameSeeker).SeekFrame(1); err != nil {
		t.Fatal(err)
	}
	if n, err := d.ReadFrames(dst); err != nil || n != 2 || !slices.Equal(dst[0], left[1:3]) {
		t.Fatalf("read %d frames into %v after seek, error %v", n, dst, err)
	}
}

func TestDecoderConvertsToTheRequestedSampleTypeAndRate(t *testing.T) {
	input := pcmTestWAVE([][]int32{{-32768, 0, 16384}}, 16)
	d, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(input), audio.WithSampleRate(24000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if f := d.PCMFormat(); f.RateHz != 24000 || f.Encoding != pcmF32 {
		t.Fatalf("resolved output format = %+v", f)
	}
	if b, err := d.NextBlock(); err != nil || b.Frames() != 2 {
		t.Fatalf("resampled input returned %d frames, %v", b.Frames(), err)
	}

	native, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = native.Close() })
	block, err := native.NextBlock()
	if err != nil || len(block) != 1 || !slices.Equal(block[0], []int32{-32768, 0, 16384}) ||
		native.PCMFormat().Encoding.Bits != 16 {
		t.Fatalf("decoder-owned PCM = %v, format %+v, error %v", block, native.PCMFormat(), err)
	}
}
