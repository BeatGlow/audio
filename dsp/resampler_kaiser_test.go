package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

func processAll(t *testing.T, r *PlanarResampler, in [][]float64, frames int) [][]float64 {
	t.Helper()
	out := make([][]float64, len(in))
	for ch := range out {
		out[ch] = make([]float64, frames)
	}
	written, _, err := r.Process(out, in)
	if err != nil {
		t.Fatal(err)
	}
	for ch := range out {
		out[ch] = out[ch][:written]
	}
	return out
}

func TestKaiserPlanarResamplerRejectsBadDesigns(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		in, out, passband, chans int
		attenuation              float64
	}{
		{"equal rates", 48_000, 48_000, 20_000, 1, 140},
		{"passband at Nyquist", 48_000, 96_000, 24_000, 1, 140},
		{"no passband", 48_000, 96_000, 0, 1, 140},
		{"no channels", 48_000, 96_000, 20_000, 0, 140},
		{"weak attenuation", 48_000, 96_000, 20_000, 1, 10},
		{"too narrow", 48_000, 96_000, 23_999, 1, 140},
	} {
		if _, err := NewKaiserPlanarResampler(tc.in, tc.out, tc.passband, tc.chans, tc.attenuation); err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
}

// Seeking to a frame and feeding input from the position it asks for must
// reproduce the output of an unbroken stream from that frame on, for exact and
// interpolated tables.
func TestKaiserPlanarResamplerSeekReproducesStream(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, tc := range []struct{ in, out, passband int }{
		{44_100, 48_000, 20_000},
		{48_000, 44_100, 20_000},
		{8_000, 192_001, 3_600}, // too many phases for exact rows
	} {
		const frames = 1200
		in := [][]float64{make([]float64, frames), make([]float64, frames)}
		for ch := range in {
			for i := range in[ch] {
				in[ch][i] = rng.Float64()*2 - 1
			}
		}
		whole, err := NewKaiserPlanarResampler(tc.in, tc.out, tc.passband, 2, 145)
		if err != nil {
			t.Fatal(err)
		}
		capacity := frames*tc.out/tc.in + 16
		want := processAll(t, whole, in, capacity)
		for _, seek := range []int64{0, 1, 777, int64(len(want[0]) - 5)} {
			r, err := NewKaiserPlanarResampler(tc.in, tc.out, tc.passband, 2, 145)
			if err != nil {
				t.Fatal(err)
			}
			var start int64
			if err := r.SeekFrame(seek, func(frame int64) error { start = frame; return nil }); err != nil {
				t.Fatal(err)
			}
			rest := [][]float64{in[0][start:], in[1][start:]}
			got := processAll(t, r, rest, capacity)
			for ch := range got {
				for i, v := range got[ch] {
					if v != want[ch][int(seek)+i] {
						t.Fatalf("%d to %d seek %d: channel %d frame %d is %v, want %v", tc.in, tc.out, seek, ch, i, v, want[ch][int(seek)+i])
					}
				}
			}
			if len(got[0]) != len(want[0])-int(seek) {
				t.Fatalf("%d to %d seek %d: %d frames, want %d", tc.in, tc.out, seek, len(got[0]), len(want[0])-int(seek))
			}
		}
	}
}

// With more phases than the table holds, rows are spaced evenly and the
// output interpolates linearly between two. The error against the kernel
// evaluated at the exact fraction of a 0.45 fs tone must stay under -135 dB,
// the worst case being (pi*f/(fs*intervals))^2/8 for a tone at f, which at
// 4,096 intervals is -144 dB (the error of linear interpolation is
// h”/8 times the squared grid step; see Smith, Digital Audio Resampling Home
// Page, "Linear interpolation of the table").
func TestKaiserPlanarResamplerInterpolationError(t *testing.T) {
	const in, out, passband = 8_000, 192_001, 3_600
	const atten = 145.0
	r, err := NewKaiserPlanarResampler(in, out, passband, 1, atten)
	if err != nil {
		t.Fatal(err)
	}
	if uint64(len(r.rows)) == r.up {
		t.Fatal("test needs an interpolated table")
	}
	const frames = 4000
	const f = 0.45 // cycles per input frame
	x := make([]float64, frames)
	for i := range x {
		x[i] = math.Sin(2 * math.Pi * f * float64(i))
	}
	got := processAll(t, r, [][]float64{x}, 100_000)[0]
	if len(got) < 50_000 {
		t.Fatalf("only %d frames", len(got))
	}
	half := r.delay
	beta := 0.1102 * (atten - 8.7)
	cutoff := (float64(in)/2 + passband) / (2 * float64(in))
	var worst float64
	for k := 12_000; k < len(got) && k < 60_000; k += 13 {
		pos := float64(k) * float64(in) / float64(out)
		n := int(math.Floor(pos))
		fraction := pos - float64(n)
		var y, sum float64
		for j := range 2 * half {
			w := kaiserSinc(float64(j)+fraction-float64(half), cutoff, half, beta)
			y += w * x[n-j]
			sum += w
		}
		worst = max(worst, math.Abs(y/sum-got[k]))
	}
	db := 20 * math.Log10(worst)
	t.Logf("interpolation error %.1f dB", db)
	if db > -135 {
		t.Errorf("interpolation error %.1f dB, want at most -135", db)
	}
}
