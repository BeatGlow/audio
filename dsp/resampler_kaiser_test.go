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
		{8_000, 15_001, 3_600},    // too many phases for exact rows
		{44_100, 192_000, 20_000}, // two stages
		{192_000, 44_100, 20_000},
		{8_000, 192_001, 3_600}, // two stages, the second interpolated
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
		for _, seek := range []int64{0, 1, int64(len(want[0]) / 3), int64(len(want[0]) - 5)} {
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
// 8,192 intervals is -150 dB (the error of linear interpolation is
// h”/8 times the squared grid step; see Smith, Digital Audio Resampling Home
// Page, "Linear interpolation of the table").
func TestKaiserPlanarResamplerInterpolationError(t *testing.T) {
	const in, out, passband = 8_000, 15_001, 3_600
	const atten = 145.0
	r, err := NewKaiserPlanarResampler(in, out, passband, 1, atten)
	if err != nil {
		t.Fatal(err)
	}
	if uint64(r.entries()) == r.up {
		t.Fatal("test needs an interpolated table")
	}
	const frames = 4000
	const f = 0.45 // cycles per input frame
	x := make([]float64, frames)
	for i := range x {
		x[i] = math.Sin(2 * math.Pi * f * float64(i))
	}
	got := processAll(t, r, [][]float64{x}, 100_000)[0]
	if len(got) < 7_000 {
		t.Fatalf("only %d frames", len(got))
	}
	half := r.delay
	beta := 0.1102 * (atten - 8.7)
	cutoff := (float64(in)/2 + passband) / (2 * float64(in))
	var worst float64
	for k := 1_000; k < len(got); k += 7 {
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

// A stream of N input frames yields ceil(N*out/in) output frames, however the
// input and the output are chunked, for a single stage and for two.
func TestKaiserPlanarResamplerFrameCountAndChunking(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, tc := range []struct{ in, out, passband int }{
		{48_000, 44_100, 20_000},
		{44_100, 192_000, 20_000}, // two stages
		{192_000, 44_100, 20_000},
		{176_400, 44_100, 20_000},
		{8_000, 24_001, 3_600},
		{24_001, 8_000, 3_600},
	} {
		for _, frames := range []int{1, 2, 331, 1000} {
			x := make([]float64, frames)
			for i := range x {
				x[i] = rng.Float64()*2 - 1
			}
			want := (frames*tc.out + tc.in - 1) / tc.in
			var reference []float64
			for _, chunks := range [][2]int{{frames, 1 << 20}, {7, 5}, {1, 300}, {256, 256}} {
				r, err := NewKaiserPlanarResampler(tc.in, tc.out, tc.passband, 1, 145)
				if err != nil {
					t.Fatal(err)
				}
				var got []float64
				dst := make([]float64, min(chunks[1], want+8))
				for off := 0; off < frames; off += chunks[0] {
					src := x[off:min(off+chunks[0], frames)]
					for len(src) > 0 || len(dst) > 0 {
						w, n, err := r.Process([][]float64{dst}, [][]float64{src})
						if err != nil {
							t.Fatal(err)
						}
						got = append(got, dst[:w]...)
						src = src[n:]
						if w == 0 {
							if len(src) != 0 {
								t.Fatalf("%d to %d: stalled with %d input frames left", tc.in, tc.out, len(src))
							}
							break
						}
					}
				}
				if len(got) != want {
					t.Fatalf("%d to %d, %d frames, chunks %v: got %d frames, want %d", tc.in, tc.out, frames, chunks, len(got), want)
				}
				if reference == nil {
					reference = got
				} else {
					for i := range got {
						if got[i] != reference[i] {
							t.Fatalf("%d to %d, %d frames, chunks %v: frame %d differs", tc.in, tc.out, frames, chunks, i)
						}
					}
				}
			}
		}
	}
}

// KaiserResamplerDelay computes, without the tables, the delay the designed
// resampler reports, for one and two stages in both directions.
func TestKaiserResamplerDelayMatchesDesign(t *testing.T) {
	rates := []int{8_000, 22_050, 44_100, 48_000, 88_200, 96_000, 176_400, 192_000, 352_800, 384_000, 768_000}
	for _, in := range rates {
		for _, out := range rates {
			if in == out {
				continue
			}
			lower := min(in, out)
			passband := lower/441*200 + lower%441*200/441
			r, err := NewKaiserPlanarResampler(in, out, passband, 1, 145)
			if err != nil {
				t.Fatalf("%d to %d: %v", in, out, err)
			}
			num, den, err := KaiserResamplerDelay(in, out, passband, 145)
			if err != nil {
				t.Fatalf("%d to %d: %v", in, out, err)
			}
			if got := (num + den/2) / den; got != int64(r.Delay()) {
				t.Errorf("%d to %d: KaiserResamplerDelay = %d/%d, resampler reports %d", in, out, num, den, r.Delay())
			}
		}
	}
	// At equal rates the filter of NewKaiserPlanarResamplerAt has one stage.
	r, err := NewKaiserPlanarResamplerAt(48_000, 48_000, 20_000, 1, 145, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if num, den, err := KaiserResamplerDelay(48_000, 48_000, 20_000, 145); err != nil || den != 1 || num != int64(r.Delay()) {
		t.Errorf("equal rates: KaiserResamplerDelay = %d/%d, %v; resampler reports %d", num, den, err, r.Delay())
	}
}

// With an offset, output k lies at offset + k*in/out, so a stream emits the
// frames whose time lies before the end of its input, and seeking must
// reproduce the unbroken stream as without an offset.
func TestKaiserPlanarResamplerOffsetCountAndSeek(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, tc := range []struct{ in, out, passband int }{
		{44_100, 48_000, 20_000},
		{48_000, 44_100, 20_000},
		{48_000, 48_000, 20_000},
		{8_000, 15_001, 3_600},    // interpolated table
		{44_100, 192_000, 20_000}, // two stages
		{192_000, 44_100, 20_000},
	} {
		for _, offset := range [][2]int64{{1, 3}, {997, 1000}, {5, 2}, {7, 1}} {
			const frames = 1200
			in := [][]float64{make([]float64, frames)}
			for i := range in[0] {
				in[0][i] = rng.Float64()*2 - 1
			}
			whole, err := NewKaiserPlanarResamplerAt(tc.in, tc.out, tc.passband, 1, 145, offset[0], offset[1])
			if err != nil {
				t.Fatal(err)
			}
			capacity := frames*tc.out/tc.in + 16
			want := processAll(t, whole, in, capacity)
			// ceil((frames - offset)*out/in) frames.
			span := (frames*offset[1] - offset[0]) * int64(tc.out)
			count := (span + int64(tc.in)*offset[1] - 1) / (int64(tc.in) * offset[1])
			if int64(len(want[0])) != count {
				t.Errorf("%d to %d offset %d/%d: %d frames, want %d", tc.in, tc.out, offset[0], offset[1], len(want[0]), count)
			}
			for _, seek := range []int64{0, 1, int64(len(want[0]) / 3), int64(len(want[0]) - 5)} {
				r, err := NewKaiserPlanarResamplerAt(tc.in, tc.out, tc.passband, 1, 145, offset[0], offset[1])
				if err != nil {
					t.Fatal(err)
				}
				var start int64
				if err := r.SeekFrame(seek, func(frame int64) error { start = frame; return nil }); err != nil {
					t.Fatal(err)
				}
				got := processAll(t, r, [][]float64{in[0][start:]}, capacity)
				if len(got[0]) != len(want[0])-int(seek) {
					t.Fatalf("%d to %d offset %d/%d seek %d: %d frames, want %d", tc.in, tc.out, offset[0], offset[1], seek, len(got[0]), len(want[0])-int(seek))
				}
				for i, v := range got[0] {
					if v != want[0][int(seek)+i] {
						t.Fatalf("%d to %d offset %d/%d seek %d: frame %d is %v, want %v", tc.in, tc.out, offset[0], offset[1], seek, i, v, want[0][int(seek)+i])
					}
				}
			}
		}
	}
}

func TestKaiserPlanarResamplerAtRejectsBadOffsets(t *testing.T) {
	for _, offset := range [][2]int64{{-1, 2}, {1, 0}, {1, -3}, {1, MaxOffsetDen + 1}} {
		if _, err := NewKaiserPlanarResamplerAt(44_100, 48_000, 20_000, 1, 145, offset[0], offset[1]); err == nil {
			t.Errorf("offset %d/%d accepted", offset[0], offset[1])
		}
	}
}
