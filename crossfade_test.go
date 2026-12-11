package audio_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

// Equal-power law: U. Zolzer (ed.), DAFX, 2nd ed., Wiley, 2011, constant-power
// panning: over frame j of M, the outgoing gain is cos(pi/2 (j+1/2)/M) and the
// incoming gain is sin(pi/2 (j+1/2)/M).

func gains(j, m int) (out, in float64) {
	x := math.Pi / 2 * (float64(j) + 0.5) / float64(m)
	return math.Cos(x), math.Sin(x)
}

func TestChainCrossfadeOverlap(t *testing.T) {
	const na, nb, m = 1000, 800, 100
	for _, follow := range []bool{false, true} {
		opts := audio.ChainOptions[float64]{CrossfadeFrames: m}
		if !follow {
			opts.Format = floatFormat(48000)
		}
		// Two runs with (1,0) and (0,1) give the two gain curves.
		run := func(va, vb float64) []float64 {
			c := newChain(t, opts, audio.Source[float64](constSource(48000, na, va)), audio.Source[float64](constSource(48000, nb, vb)))
			return drain[float64](t, c, 77)
		}
		fadeOut, fadeIn := run(1, 0), run(0, 1)
		if len(fadeOut) != na+nb-m {
			t.Fatalf("follow=%v: %d frames, want %d", follow, len(fadeOut), na+nb-m)
		}
		both := 0
		for k := range fadeOut {
			switch {
			case k < na-m:
				if fadeOut[k] != 1 || fadeIn[k] != 0 {
					t.Fatalf("frame %d before the overlap: %v %v", k, fadeOut[k], fadeIn[k])
				}
			case k < na:
				j := k - (na - m)
				wo, wi := gains(j, m)
				if math.Abs(fadeOut[k]-wo) > 1e-12 || math.Abs(fadeIn[k]-wi) > 1e-12 {
					t.Fatalf("frame %d: gains %v %v, want %v %v", k, fadeOut[k], fadeIn[k], wo, wi)
				}
				if fadeOut[k] > 0 && fadeIn[k] > 0 {
					both++
				}
				if s := fadeOut[k]*fadeOut[k] + fadeIn[k]*fadeIn[k]; math.Abs(s-1) > 1e-12 {
					t.Fatalf("frame %d: squared gains add to %v", k, s)
				}
			default:
				if fadeOut[k] != 0 || fadeIn[k] != 1 {
					t.Fatalf("frame %d after the overlap: %v %v", k, fadeOut[k], fadeIn[k])
				}
			}
		}
		if both != m {
			t.Errorf("follow=%v: both sources contribute to %d frames, want %d", follow, both, m)
		}
	}
}

func TestChainCrossfadeBoundariesAndResampling(t *testing.T) {
	// 1 s at 44.1 kHz ends at output frame 48000; a 480 frame overlap starts
	// the next source at frame 47520.
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000), CrossfadeFrames: 480},
		audio.Source[float64](constSource(44100, 44100, 1)), audio.Source[float64](constSource(48000, 48000, 1)))
	out := drain[float64](t, c, 1000)
	if len(out) != 48000-480+48000 {
		t.Fatalf("%d frames", len(out))
	}
	got := c.TakeBoundaries()
	if want := []audio.ChainBoundary{{0, 0}, {1, 47520}}; !slices.Equal(got, want) {
		t.Fatalf("boundaries %v, want %v", got, want)
	}
	// Equal-power crossfade of equal signals rises to sqrt(2) at the middle
	// and is flat 1 elsewhere, apart from the filter edges.
	if math.Abs(out[20000]-1) > 1e-3 || math.Abs(out[70000]-1) > 1e-3 {
		t.Errorf("steady state %v and %v, want 1", out[20000], out[70000])
	}
}

func TestChainCrossfadeShortSource(t *testing.T) {
	// The overlap is min(CrossfadeFrames, length of the outgoing source).
	const m = 100
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000), CrossfadeFrames: m},
		audio.Source[float64](constSource(48000, 50, 1)), audio.Source[float64](constSource(48000, 300, 0)))
	out := drain[float64](t, c, 64)
	if len(out) != 300 {
		t.Fatalf("%d frames, want 300", len(out))
	}
	for j := range 50 {
		if want, _ := gains(j, 50); math.Abs(out[j]-want) > 1e-12 {
			t.Fatalf("frame %d is %v, want %v", j, out[j], want)
		}
	}
	if b := c.TakeBoundaries(); b[1].Frame != 0 {
		t.Fatalf("boundaries %v", b)
	}
	// The same rule holds for the standalone source.
	s, err := audio.Crossfade[float64](constSource(48000, 50, 1), constSource(48000, 300, 0), m)
	if err != nil {
		t.Fatal(err)
	}
	if got := drain[float64](t, s, 64); !slices.Equal(got, out) {
		t.Fatal("standalone Crossfade differs from the chain")
	}
}

func TestChainCrossfadeShortMiddleSource(t *testing.T) {
	// A source shorter than two overlaps has both envelopes, which multiply.
	const m = 40
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000), CrossfadeFrames: m},
		audio.Source[float64](constSource(48000, 100, 0)), audio.Source[float64](constSource(48000, 60, 1)),
		audio.Source[float64](constSource(48000, 100, 0)))
	out := drain[float64](t, c, 50)
	if len(out) != 100+60+100-2*m {
		t.Fatalf("%d frames", len(out))
	}
	// The middle source spans frames 60 to 119. Its gain is the product of
	// the fade in over frames 60 to 99 and the fade out over frames 80 to 119.
	for k, v := range out {
		g := 0.0
		if k >= 60 && k < 120 {
			g = 1
			if k < 60+m {
				_, g1 := gains(k-60, m)
				g *= g1
			}
			if k >= 120-m {
				g0, _ := gains(k-(120-m), m)
				g *= g0
			}
		}
		if math.Abs(v-g) > 1e-12 {
			t.Fatalf("frame %d is %v, want %v", k, v, g)
		}
	}
}

func TestCrossfadeStandalone(t *testing.T) {
	enc := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	r := rand.New(rand.NewPCG(5, 6))
	a, b := make([]int16, 3000), make([]int16, 2500)
	for i := range a {
		a[i] = int16(r.IntN(1<<16) - 1<<15)
	}
	for i := range b {
		b[i] = int16(r.IntN(1<<16) - 1<<15)
	}
	const m = 700
	s, err := audio.Crossfade[int16](planeOf(48000, enc, a), planeOf(48000, enc, b), m)
	if err != nil {
		t.Fatal(err)
	}
	got := drain[int16](t, s, 513)
	if len(got) != len(a)+len(b)-m {
		t.Fatalf("%d frames, want %d", len(got), len(a)+len(b)-m)
	}
	// Integer PCM is mixed in float64 and rounded to nearest, ties away from
	// zero, with saturation.
	for k, v := range got {
		var want float64
		switch {
		case k < len(a)-m:
			want = float64(a[k])
		case k < len(a):
			j := k - (len(a) - m)
			wo, wi := gains(j, m)
			want = math.Round(wo*float64(a[k]) + wi*float64(b[j]))
			want = math.Min(math.Max(want, -32768), 32767)
		default:
			want = float64(b[k-len(a)+m])
		}
		if float64(v) != want {
			t.Fatalf("frame %d is %d, want %v", k, v, want)
		}
	}
	// The chain with the same overlap gives the same frames.
	c := newChain(t, audio.ChainOptions[int16]{CrossfadeFrames: m},
		audio.Source[int16](planeOf(48000, enc, a)), audio.Source[int16](planeOf(48000, enc, b)))
	if chain := drain[int16](t, c, 400); !slices.Equal(chain, got) {
		diff := 0
		for i := range got {
			if chain[i] != got[i] {
				diff++
			}
		}
		t.Fatalf("chain differs from Crossfade in %d frames", diff)
	}
}

func TestCrossfadeSaturates(t *testing.T) {
	enc := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	full := func(v int16) []int16 {
		s := make([]int16, 400)
		for i := range s {
			s[i] = v
		}
		return s
	}
	s, err := audio.Crossfade[int16](planeOf(48000, enc, full(32767)), planeOf(48000, enc, full(32767)), 200)
	if err != nil {
		t.Fatal(err)
	}
	peak := int16(0)
	for _, v := range drain[int16](t, s, 100) {
		if v < 0 {
			t.Fatalf("overflow: %d", v)
		}
		peak = max(peak, v)
	}
	if peak != 32767 {
		t.Fatalf("peak %d, want 32767", peak)
	}
}

func TestCrossfadeShortSecond(t *testing.T) {
	// A second source shorter than the overlap counts as silent after its end.
	const m = 100
	s, err := audio.Crossfade[float64](constSource(48000, 200, 1), constSource(48000, 30, 1), m)
	if err != nil {
		t.Fatal(err)
	}
	got := drain[float64](t, s, 33)
	if len(got) != 200 {
		t.Fatalf("%d frames, want 200", len(got))
	}
	for j := range m {
		wo, wi := gains(j, m)
		want := wo
		if j < 30 {
			want += wi
		}
		if math.Abs(got[100+j]-want) > 1e-12 {
			t.Fatalf("frame %d is %v, want %v", 100+j, got[100+j], want)
		}
	}
}

func TestCrossfadeValidation(t *testing.T) {
	a := audio.Source[float64](constSource(48000, 10, 0))
	if _, err := audio.Crossfade[float64](a, constSource(44100, 10, 0), 4); err == nil {
		t.Error("different formats accepted")
	}
	if _, err := audio.Crossfade[float64](a, nil, 4); err == nil {
		t.Error("nil source accepted")
	}
	if _, err := audio.Crossfade[float64](a, constSource(48000, 10, 0), -1); err == nil {
		t.Error("negative length accepted")
	}
	s, err := audio.Crossfade[float64](constSource(48000, 10, 1), constSource(48000, 10, 2), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := drain[float64](t, s, 7); len(got) != 20 || got[9] != 1 || got[10] != 2 {
		t.Fatalf("zero overlap: %v", got)
	}
}
