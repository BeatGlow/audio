package dsp_test

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio/dsp"
)

// sincTone returns n frames of a sine at normalized frequency f (cycles per frame).
func sincTone(n int, f, phase float64) []float32 {
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(math.Sin(2*math.Pi*f*float64(i) + phase))
	}
	return x
}

// fitTone returns the amplitude and phase of a sinusoid at normalized
// frequency f in y[skip:] using a Hann-weighted correlation.
func fitTone(y []float32, f float64, skip int) (amplitude, phase float64) {
	var sc, ss, n float64
	for i := skip; i < len(y); i++ {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i-skip)/float64(len(y)-skip))
		a := 2 * math.Pi * f * float64(i)
		sc += w * float64(y[i]) * math.Cos(a)
		ss += w * float64(y[i]) * math.Sin(a)
		n += w
	}
	return 2 * math.Hypot(sc, ss) / n, math.Atan2(sc, ss)
}

func foldHz(f, rate float64) float64 {
	f = math.Mod(f, rate)
	if f > rate/2 {
		f = rate - f
	}
	return f
}

func newSinc(t *testing.T, cfg dsp.SincConfig) *dsp.SincResampler {
	t.Helper()
	r, err := dsp.NewSincResampler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The stated design guarantee: flat within 0.01 dB below the passband edge
// and at least 85 dB of attenuation above the stopband edge, for both the
// exact-phase and the interpolated tables.
func TestSincResamplerPassbandAndStopband(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inputHz  float64
		up, down int
	}{
		{"exact", 164208, 3, 10},
		{"interpolated", 164208, 8000, 27368},
		{"unity", 100000, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outHz := tc.inputHz * float64(tc.up) / float64(tc.down)
			passband, stopband := 0.4*outHz, 0.5*outHz
			if tc.up == tc.down {
				passband, stopband = 0.2*tc.inputHz, 0.25*tc.inputHz
			}
			r := newSinc(t, dsp.SincConfig{
				InputHz: tc.inputHz, Up: tc.up, Down: tc.down,
				PassbandHz: passband, StopbandHz: stopband, AttenuationDB: 90,
			})
			const frames = 60000
			for k := 0; k <= 20; k++ {
				f := passband * float64(k) / 20 / tc.inputHz
				if k == 0 {
					f = 0.001
				}
				r.Reset()
				y := r.Append(nil, sincTone(frames, f, 0.4))
				got, _ := fitTone(y, f*tc.inputHz/outHz, len(y)/10)
				if db := 20 * math.Log10(got); math.Abs(db) > 0.01 {
					t.Errorf("%.0f Hz gain %.4f dB, want 0 dB within 0.01", f*tc.inputHz, db)
				}
			}
			// Tones above the stopband edge fold into the output band
			// unless the filter removes them.
			for k := 0; k <= 10; k++ {
				f := stopband + (tc.inputHz/2-stopband)*float64(k)/10
				fa := foldHz(f, outHz)
				if fa > passband || tc.up == tc.down {
					continue
				}
				r.Reset()
				y := r.Append(nil, sincTone(frames, f/tc.inputHz, 0.4))
				got, _ := fitTone(y, fa/outHz, len(y)/10)
				if db := 20 * math.Log10(got+1e-12); db > -85 {
					t.Errorf("%.0f Hz aliases to %.0f Hz at %.1f dB, want below -85 dB", f, fa, db)
				}
			}
		})
	}
}

func TestSincResamplerOutputCountIsExactRatio(t *testing.T) {
	for _, tc := range []struct{ up, down, frames int }{
		{3, 10, 100000}, {3, 10, 99999}, {8000, 27368, 123457}, {1, 7, 1}, {1, 7, 8},
	} {
		r := newSinc(t, dsp.SincConfig{
			InputHz: 100000, Up: tc.up, Down: tc.down,
			PassbandHz: 10000, StopbandHz: 20000, AttenuationDB: 70,
		})
		got := len(r.Append(nil, make([]float32, tc.frames)))
		want := (tc.frames*tc.up + tc.down - 1) / tc.down
		if got != want {
			t.Errorf("%d/%d over %d frames gave %d outputs, want %d", tc.up, tc.down, tc.frames, got, want)
		}
	}
}

func TestSincResamplerIgnoresChunking(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	x := make([]float32, 40000)
	for i := range x {
		x[i] = rng.Float32()*2 - 1
	}
	for _, tc := range []struct{ up, down int }{{3, 10}, {8000, 27368}} {
		cfg := dsp.SincConfig{
			InputHz: 164208, Up: tc.up, Down: tc.down,
			PassbandHz: 20000, StopbandHz: 24000, AttenuationDB: 80,
			Equalizer: []float64{1.1, -0.05, 0},
		}
		want := newSinc(t, cfg).Append(nil, x)
		r := newSinc(t, cfg)
		var got []float32
		for rest := x; len(rest) > 0; {
			n := min(len(rest), rng.IntN(3000))
			got = r.Append(got, rest[:n])
			rest = rest[n:]
		}
		if len(got) != len(want) {
			t.Fatalf("%d/%d: %d outputs, want %d", tc.up, tc.down, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%d/%d: output %d = %v, want %v", tc.up, tc.down, i, got[i], want[i])
			}
		}
	}
}

func TestSincResamplerResetRestartsStream(t *testing.T) {
	cfg := dsp.SincConfig{
		InputHz: 164208, Up: 8000, Down: 27368,
		PassbandHz: 20000, StopbandHz: 24000, AttenuationDB: 80,
	}
	x := sincTone(20000, 0.01, 0)
	r := newSinc(t, cfg)
	want := r.Append(nil, x)
	r.Append(nil, sincTone(7777, 0.2, 1))
	r.Reset()
	got := r.Append(nil, x)
	if len(got) != len(want) {
		t.Fatalf("%d outputs after reset, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("output %d after reset = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestSincResamplerDelayMatchesPhase(t *testing.T) {
	const inputHz, up, down = 164208.0, 8000, 27368
	r := newSinc(t, dsp.SincConfig{
		InputHz: inputHz, Up: up, Down: down,
		PassbandHz: 20000, StopbandHz: 24000, AttenuationDB: 80,
	})
	const f = 3000.0 / inputHz
	y := r.Append(nil, sincTone(60000, f, 0))
	// Output k is the input signal at k*down/up - delay input frames.
	step := float64(down) / up
	var sc, ss float64
	for k := 2000; k < len(y)-2000; k++ {
		arg := 2 * math.Pi * f * (float64(k)*step - r.Delay())
		sc += float64(y[k]) * math.Cos(arg)
		ss += float64(y[k]) * math.Sin(arg)
	}
	if math.Abs(ss) < 500*math.Abs(sc) {
		t.Fatalf("output is not the input delayed by %v frames: in-phase %v, quadrature %v", r.Delay(), ss, sc)
	}
}

func TestSincResamplerConstantInputGivesConstant(t *testing.T) {
	for _, ratio := range []struct{ up, down int }{{3, 10}, {8000, 27368}} {
		up := ratio.up
		r := newSinc(t, dsp.SincConfig{
			InputHz: 164208, Up: up, Down: ratio.down,
			PassbandHz: 20000, StopbandHz: 24000, AttenuationDB: 80,
			Equalizer: []float64{1.2, -0.1},
		})
		x := make([]float32, 8000)
		for i := range x {
			x[i] = 0.5
		}
		y := r.Append(nil, x)
		for i, v := range y[len(y)/2:] {
			if math.Abs(float64(v)-0.5) > 1e-6 {
				t.Fatalf("up %d: output %d of constant 0.5 = %v", up, i, v)
			}
		}
	}
}

// Linear interpolation between kernel phases must stay far below the
// stopband level of the design.
func TestSincResamplerInterpolationMatchesExactPhases(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	x := make([]float32, 30000)
	for i := range x {
		x[i] = rng.Float32()*2 - 1
	}
	cfg := dsp.SincConfig{
		InputHz: 164208, Up: 8000, Down: 27368,
		PassbandHz: 20000, StopbandHz: 24000, AttenuationDB: 90,
	}
	cfg.Phases = 4096
	exact := newSinc(t, cfg).Append(nil, x)
	cfg.Phases = 128
	approx := newSinc(t, cfg).Append(nil, x)
	var errPower, power float64
	for i := range exact {
		d := float64(approx[i] - exact[i])
		errPower += d * d
		power += float64(exact[i]) * float64(exact[i])
	}
	if db := 10 * math.Log10(errPower/power); db > -90 {
		t.Fatalf("interpolation error %.1f dB below the signal, want at most -90 dB", db)
	}
}

func TestSincResamplerRejectsInvalidConfigs(t *testing.T) {
	good := dsp.SincConfig{
		InputHz: 100000, Up: 1, Down: 2,
		PassbandHz: 10000, StopbandHz: 20000, AttenuationDB: 80,
	}
	for name, mutate := range map[string]func(*dsp.SincConfig){
		"upsampling":          func(c *dsp.SincConfig) { c.Up = 3 },
		"zero rate":           func(c *dsp.SincConfig) { c.InputHz = 0 },
		"inverted band":       func(c *dsp.SincConfig) { c.StopbandHz = 5000 },
		"beyond input band":   func(c *dsp.SincConfig) { c.StopbandHz = 60000 },
		"weak attenuation":    func(c *dsp.SincConfig) { c.AttenuationDB = 10 },
		"impossible kernel":   func(c *dsp.SincConfig) { c.StopbandHz = 10001 },
		"too few phases":      func(c *dsp.SincConfig) { c.Phases = 1 },
		"non-positive factor": func(c *dsp.SincConfig) { c.Down = 0 },
	} {
		cfg := good
		mutate(&cfg)
		if _, err := dsp.NewSincResampler(cfg); err == nil {
			t.Errorf("%s: config was accepted", name)
		}
	}
	if _, err := dsp.NewSincResampler(good); err != nil {
		t.Fatal(err)
	}
}
