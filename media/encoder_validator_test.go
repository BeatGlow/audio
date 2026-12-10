package media

import (
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio"
)

// TestFastFrameValidator compares the branch-free range check with a direct
// comparison on random planes, at the depth edges and for odd lengths.
func TestFastFrameValidator(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for bits := 1; bits <= 31; bits++ {
		signed := encoderFrameValidator[int32](audio.Encoding{Kind: audio.SignedPCM, Bits: bits})
		unsigned := encoderFrameValidator[uint32](audio.Encoding{Kind: audio.UnsignedPCM, Bits: bits})
		lo, hi := -(int64(1) << (bits - 1)), int64(1)<<(bits-1)
		for _, n := range []int{1, 2, 3, 4, 5, 7, 8, 9, 31, 33} {
			for trial := range 40 {
				planes := audio.Buffer[int32]{make([]int32, n), make([]int32, n)}
				uplanes := audio.Buffer[uint32]{make([]uint32, n), make([]uint32, n)}
				for ch := range planes {
					for i := range planes[ch] {
						planes[ch][i] = int32(rng.Int64N(hi-lo) + lo)
						uplanes[ch][i] = uint32(rng.Int64N(hi * 2))
					}
				}
				if trial%2 == 1 {
					ch, i := rng.IntN(2), rng.IntN(n)
					switch trial % 8 {
					case 1:
						planes[ch][i], uplanes[ch][i] = int32(hi), uint32(2*hi)
					case 3:
						planes[ch][i], uplanes[ch][i] = int32(lo-1), uint32(2*hi)+uint32(rng.IntN(100))
					case 5:
						planes[ch][i], uplanes[ch][i] = int32(hi-1), uint32(2*hi-1)
					default:
						planes[ch][i], uplanes[ch][i] = int32(lo), 0
					}
				}
				want, uwant := true, true
				for ch := range planes {
					for i := range planes[ch] {
						if v := int64(planes[ch][i]); v < lo || v >= hi {
							want = false
						}
						if uint64(uplanes[ch][i]) >= uint64(2*hi) {
							uwant = false
						}
					}
				}
				if got := signed(planes); got != want {
					t.Fatalf("signed %d bits n=%d: got %v, want %v: %v", bits, n, got, want, planes)
				}
				if got := unsigned(uplanes); got != uwant {
					t.Fatalf("unsigned %d bits n=%d: got %v, want %v: %v", bits, n, got, uwant, uplanes)
				}
			}
		}
	}
}
