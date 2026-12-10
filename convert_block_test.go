package audio_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestConvertBlock(t *testing.T) {
	s16 := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	u8 := audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}
	f32 := audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	f64 := audio.Encoding{Kind: audio.FloatPCM, Bits: 64}

	t.Run("signed to float", func(t *testing.T) {
		src := audio.Buffer[int32]{{0, 16384, -32768}, {1, 2, 3}}
		out, err := audio.ConvertBlock[float32](nil, src, s16, f32)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out[0], []float32{0, 0.5, -1}) || out.Channels() != 2 || out.Frames() != 3 {
			t.Fatalf("out = %v", out)
		}
	})
	t.Run("native unsigned codes in int32 planes", func(t *testing.T) {
		src := audio.Buffer[int32]{{128, 255, 0}}
		out, err := audio.ConvertBlock[int16](nil, src, u8, s16)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out[0], []int16{0, 32512, -32768}) {
			t.Fatalf("out = %v", out)
		}
	})
	t.Run("float to integer rounds and saturates", func(t *testing.T) {
		src := audio.Buffer[float64]{{0.5, 2, -2}}
		out, err := audio.ConvertBlock[int16](nil, src, f64, s16)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out[0], []int16{16384, 32767, -32768}) {
			t.Fatalf("out = %v", out)
		}
	})
	t.Run("reuses the destination", func(t *testing.T) {
		dst := audio.Buffer[int16]{make([]int16, 0, 8), make([]int16, 0, 8)}
		src := audio.Buffer[float32]{{0.5, 0.25}, {-0.5, 0}}
		out, err := audio.ConvertBlock(dst, src, f32, s16)
		if err != nil {
			t.Fatal(err)
		}
		if &out[0][0] != &dst[0][:1][0] || !slices.Equal(out[1], []int16{-16384, 0}) {
			t.Fatalf("out = %v", out)
		}
		// A larger block grows the planes.
		big := audio.Buffer[float32]{make([]float32, 20), make([]float32, 20)}
		out, err = audio.ConvertBlock(out, big, f32, s16)
		if err != nil || out.Frames() != 20 {
			t.Fatalf("grown: %d frames, %v", out.Frames(), err)
		}
	})
	t.Run("same type is lent", func(t *testing.T) {
		src := audio.Buffer[int32]{{1, 2, 3}}
		dst := audio.Buffer[int32]{make([]int32, 3)}
		out, err := audio.ConvertBlock(dst, src, s16, s16)
		if err != nil {
			t.Fatal(err)
		}
		if &out[0][0] != &src[0][0] {
			t.Fatal("identity conversion copied")
		}
	})
	t.Run("uses the shortest plane", func(t *testing.T) {
		src := audio.Buffer[int32]{{1, 2, 3}, {4, 5}}
		out, err := audio.ConvertBlock[int16](nil, src, s16, s16)
		if err != nil || out.Frames() != 2 || len(out[0]) != 2 {
			t.Fatalf("out = %v, %v", out, err)
		}
	})
	t.Run("errors", func(t *testing.T) {
		for name, run := range map[string]func() error{
			"nil block": func() error {
				_, err := audio.ConvertBlock[int16](nil, nil, s16, s16)
				return err
			},
			"float block with integer encoding": func() error {
				_, err := audio.ConvertBlock[int16](nil, audio.Buffer[float32]{{0}}, s16, s16)
				return err
			},
			"float block of the wrong width": func() error {
				_, err := audio.ConvertBlock[float32](nil, audio.Buffer[float64]{{0}}, f32, f32)
				return err
			},
			"integer block with float encoding": func() error {
				_, err := audio.ConvertBlock[float32](nil, audio.Buffer[int32]{{0}}, f32, f32)
				return err
			},
			"output type too narrow": func() error {
				_, err := audio.ConvertBlock[int16](nil, audio.Buffer[int32]{{0}}, s16, audio.Encoding{Kind: audio.SignedPCM, Bits: 24})
				return err
			},
			"input bits out of range": func() error {
				_, err := audio.ConvertBlock[int16](nil, audio.Buffer[int32]{{0}}, audio.Encoding{Kind: audio.SignedPCM, Bits: 40}, s16)
				return err
			},
			"unsupported block": func() error {
				_, err := audio.ConvertBlock[int32](nil, audio.Buffer[int16]{{0}}, s16, s16)
				return err
			},
		} {
			if err := run(); !errors.Is(err, audio.ErrFormat) {
				t.Errorf("%s: error = %v", name, err)
			}
		}
	})
}
