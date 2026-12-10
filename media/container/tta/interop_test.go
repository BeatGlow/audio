package tta_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/container/tta"
)

// signal makes planes that exercise the coder: noise at full scale, a
// square wave, silence, and quiet noise, one after the other.
func signal(channels, bits, frames int, seed uint64) [][]int32 {
	rng := rand.New(rand.NewPCG(seed, 1))
	lo, hi := -(int32(1) << (bits - 1)), int32(1)<<(bits-1)-1
	out := make([][]int32, channels)
	for c := range out {
		out[c] = make([]int32, frames)
		for i := range out[c] {
			switch seg := i * 5 / frames; seg {
			case 0:
				out[c][i] = lo + rng.Int32N(hi-lo+1)
			case 1:
				if (i/(7+c))%2 == 0 {
					out[c][i] = hi
				} else {
					out[c][i] = lo
				}
			case 2:
				out[c][i] = 0
			case 3:
				out[c][i] = rng.Int32N(9) - 4
			default:
				out[c][i] = int32(float64(hi) * 0.5 * float64(i%200-100) / 100)
			}
		}
	}
	return out
}

func TestFFmpegDecodesOurFiles(t *testing.T) {
	for _, bits := range []int{8, 16, 24} {
		for channels := 1; channels <= 8; channels++ {
			t.Run(fmt.Sprintf("%dbit-%dch", bits, channels), func(t *testing.T) {
				frames := 3000 + 97*channels
				p := signal(channels, bits, frames, uint64(bits*10+channels))
				f := audio.Format{
					RateHz:   44100,
					Layout:   audio.LayoutFromMask(channels, 0),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
				}
				var out bytes.Buffer
				writeFile(t, tta.Container{}, f, p, &out)
				// Our reader returns what was written.
				_, back, err := planes(t, bytes.NewReader(out.Bytes()))
				if err != nil || !equalPlanes(back, p) {
					t.Fatalf("round trip: %v", err)
				}
				want := pcmHash(p, bits)
				if got := ffmpegPCM(t, out.Bytes(), bits); got != want {
					t.Errorf("FFmpeg decodes our file to %s, want %s", got, want)
				}
			})
		}
	}
}
