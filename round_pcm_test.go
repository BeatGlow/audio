package audio_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

// The expected codes follow the rule, not our output. An n-bit code is the
// value times 2^(n-1), saturated to -2^(n-1) and 2^(n-1)-1 (two's complement
// range). Unsigned PCM adds the midpoint 2^(n-1), which is silence (8-bit WAVE
// data, Microsoft and IBM, Multimedia Programming Interface and Data
// Specifications 1.0, 1991: tag S). Exact ties round half away from zero
// (tag C, the user's choice of 2026-12-08) and NaN maps to silence (tag C,
// approved by the user).
func TestRoundPCM(t *testing.T) {
	// code returns the normalized value whose n-bit scaled value is c.
	code := func(c float64, bits int) float64 { return math.Ldexp(c, 1-bits) }
	below := func(x float64) float64 { return math.Nextafter(x, 0) }
	for _, tt := range []struct {
		name     string
		encoding audio.Encoding
		value    float64
		want     float64
	}{
		{"s8 zero", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, 0, 0},
		{"s8 +0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, code(0.5, 8), 1},
		{"s8 -0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, code(-0.5, 8), -1},
		{"s8 +2.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, code(2.5, 8), 3},
		{"s8 -2.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, code(-2.5, 8), -3},
		{"s8 below tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, below(code(2.5, 8)), 2},
		{"s8 full scale", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, 1, 127},
		{"s8 -1", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, -1, -128},
		{"s8 +2", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, 2, 127},
		{"s8 -2", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, -2, -128},
		{"s8 NaN", audio.Encoding{Kind: audio.SignedPCM, Bits: 8}, math.NaN(), 0},

		{"s16 +0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, code(0.5, 16), 1},
		{"s16 -1.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, code(-1.5, 16), -2},
		{"s16 top tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, code(32766.5, 16), 32767},
		{"s16 full scale", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, 1, 32767},
		{"s16 -1", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, -1, -32768},
		{"s16 +Inf", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, math.Inf(1), 32767},
		{"s16 -Inf", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, math.Inf(-1), -32768},
		{"s16 NaN", audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, math.NaN(), 0},

		{"s24 +0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, code(0.5, 24), 1},
		{"s24 -0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, code(-0.5, 24), -1},
		{"s24 full scale", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, 1, 1<<23 - 1},
		{"s24 -1", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, -1, -1 << 23},
		{"s24 NaN", audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, math.NaN(), 0},

		{"s32 +2.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, code(2.5, 32), 3},
		{"s32 -0.5 tie", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, code(-0.5, 32), -1},
		{"s32 full scale", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, 1, math.MaxInt32},
		{"s32 -1", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, -1, math.MinInt32},
		{"s32 +Inf", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, math.Inf(1), math.MaxInt32},
		{"s32 NaN", audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, math.NaN(), 0},

		{"u8 zero", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, 0, 128},
		{"u8 +0.5 tie", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, code(0.5, 8), 129},
		{"u8 -0.5 tie", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, code(-0.5, 8), 127},
		{"u8 full scale", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, 1, 255},
		{"u8 -1", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, -1, 0},
		{"u8 +2", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, 2, 255},
		{"u8 -2", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, -2, 0},
		{"u8 NaN", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, math.NaN(), 128},

		// The documented float result: scale 1, no offset (tag C).
		{"f32 0.7", audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, 0.7, 0},
		{"f32 -0.5", audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, -0.5, -1},
		{"f32 -0.4", audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, -0.4, 0},
		{"f32 NaN", audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, math.NaN(), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := audio.RoundPCM(tt.value, tt.encoding); got != tt.want {
				t.Errorf("RoundPCM(%v, %+v) = %v, want %v", tt.value, tt.encoding, got, tt.want)
			}
			if got := audio.NewPCMRounder(tt.encoding).Round(tt.value); got != tt.want {
				t.Errorf("NewPCMRounder(%+v).Round(%v) = %v, want %v", tt.encoding, tt.value, got, tt.want)
			}
		})
	}
}
