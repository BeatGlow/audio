package dsp_test

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio/dsp"
)

// boxcarPower returns the impulse response of order cascaded length-factor
// boxcar filters, the FIR form of a CIC filter.
func boxcarPower(order, factor int) []int64 {
	h := []int64{1}
	for range order {
		next := make([]int64, len(h)+factor-1)
		for i, v := range h {
			for j := range factor {
				next[i+j] += v
			}
		}
		h = next
	}
	return h
}

func randomInput(n int, seed uint64) []int32 {
	rng := rand.New(rand.NewPCG(seed, 1))
	x := make([]int32, n)
	for i := range x {
		x[i] = int32(rng.IntN(1<<20)) - 1<<19
	}
	return x
}

func TestCICDecimatorEqualsDirectFIRForm(t *testing.T) {
	x := randomInput(600, 1)
	for _, order := range []int{1, 2, 3, 4, 5, 6, 8} {
		for _, factor := range []int{1, 2, 5, 7, 13} {
			c, err := dsp.NewCICDecimator(order, factor, 0.25)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Process(nil, x)
			h := boxcarPower(order, factor)
			span := math.Pow(float64(factor), float64(order))
			if want := len(x) / factor; len(got) != want {
				t.Fatalf("order %d factor %d: %d outputs, want %d", order, factor, len(got), want)
			}
			for k, y := range got {
				end := k*factor + factor - 1
				var sum int64
				for i, w := range h {
					if end-i >= 0 {
						sum += w * int64(x[end-i])
					}
				}
				if want := float32(float64(sum) * (0.25 / span)); y != want {
					t.Fatalf("order %d factor %d output %d = %v, want %v", order, factor, k, y, want)
				}
			}
		}
	}
}

func TestCICDecimatorIgnoresChunking(t *testing.T) {
	x := randomInput(5000, 2)
	for _, order := range []int{4, 5} {
		whole, err := dsp.NewCICDecimator(order, 6, 1)
		if err != nil {
			t.Fatal(err)
		}
		want := whole.Process(nil, x)
		split, _ := dsp.NewCICDecimator(order, 6, 1)
		rng := rand.New(rand.NewPCG(3, 3))
		var got []float32
		for rest := x; len(rest) > 0; {
			n := min(len(rest), rng.IntN(20))
			got = split.Process(got, rest[:n])
			rest = rest[n:]
		}
		if len(got) != len(want) {
			t.Fatalf("order %d: %d outputs, want %d", order, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("order %d output %d = %v, want %v", order, i, got[i], want[i])
			}
		}
	}
}

func TestCICDecimatorDelayAndDCGain(t *testing.T) {
	const order, factor = 5, 6
	c, _ := dsp.NewCICDecimator(order, factor, 2)
	// A linear ramp passes a linear-phase filter shifted by its group
	// delay, scaled by the gain.
	ramp := make([]int32, 600)
	for i := range ramp {
		ramp[i] = int32(i)
	}
	for k, y := range c.Process(nil, ramp) {
		if k*factor < order*factor {
			continue // filter not yet full
		}
		end := float64(k*factor + factor - 1)
		if want := 2 * (end - c.Delay()); math.Abs(float64(y)-want) > 1e-3 {
			t.Fatalf("ramp output %d = %v, want %v", k, y, want)
		}
	}
	c.Reset()
	flat := make([]int32, 300)
	for i := range flat {
		flat[i] = -1234
	}
	out := c.Process(nil, flat)
	if got, want := out[len(out)-1], float32(-2468); got != want {
		t.Fatalf("DC output = %v, want %v", got, want)
	}
}

func TestCICDecimatorResetForgetsInput(t *testing.T) {
	x := randomInput(1000, 4)
	c, _ := dsp.NewCICDecimator(5, 7, 1)
	want := c.Process(nil, x)
	c.Process(nil, randomInput(333, 5))
	c.Reset()
	got := c.Process(nil, x)
	if len(got) != len(want) {
		t.Fatalf("%d outputs after reset, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("output %d after reset = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestCICResponseMatchesMeasuredSine(t *testing.T) {
	const order, factor, inputHz = 4, 6, 6000.0
	for _, nu := range []float64{0.02, 0.1, 0.25, 0.4, 0.7, 0.95} {
		c, _ := dsp.NewCICDecimator(order, factor, 1)
		f := nu * inputHz / factor
		x := make([]int32, 60000)
		for i := range x {
			x[i] = int32(math.Round(1e6 * math.Sin(2*math.Pi*f*float64(i)/inputHz)))
		}
		y := c.Process(nil, x)
		var sum float64
		for _, v := range y[len(y)/2:] {
			sum += float64(v) * float64(v)
		}
		got := math.Sqrt(2*sum/float64(len(y)-len(y)/2)) / 1e6
		want := dsp.CICResponse(order, factor, nu)
		if math.Abs(got-want) > 0.02*want+1e-4 {
			t.Fatalf("nu %v: measured %v, response %v", nu, got, want)
		}
	}
}

func TestCICEqualizerFlattensPassband(t *testing.T) {
	const order, factor, passband = 5, 6, 0.122
	taps, err := dsp.CICEqualizer(order, factor, passband, 2)
	if err != nil {
		t.Fatal(err)
	}
	sum := taps[0]
	for _, c := range taps[1:] {
		sum += 2 * c
	}
	if math.Abs(sum-1) > 1e-12 {
		t.Fatalf("equalizer DC gain = %v, want 1", sum)
	}
	var worstBefore, worstAfter float64
	for i := 0; i <= 200; i++ {
		nu := passband * float64(i) / 200
		h := dsp.CICResponse(order, factor, nu)
		gain := taps[0]
		for k, c := range taps[1:] {
			gain += 2 * c * math.Cos(2*math.Pi*float64(k+1)*nu)
		}
		worstBefore = math.Max(worstBefore, math.Abs(20*math.Log10(h)))
		worstAfter = math.Max(worstAfter, math.Abs(20*math.Log10(h*gain)))
	}
	if worstBefore < 0.5 {
		t.Fatalf("test needs a visible droop, have %v dB", worstBefore)
	}
	if worstAfter > 0.002 {
		t.Fatalf("equalized passband deviates %v dB, want at most 0.002 dB (droop was %v dB)", worstAfter, worstBefore)
	}
}

func TestCICRejectsInvalidParameters(t *testing.T) {
	for _, tc := range [][2]int{{0, 4}, {9, 4}, {3, 0}, {8, 1 << 10}} {
		if _, err := dsp.NewCICDecimator(tc[0], tc[1], 1); err == nil {
			t.Errorf("order %d factor %d was accepted", tc[0], tc[1])
		}
	}
	if _, err := dsp.CICEqualizer(5, 6, 0.6, 2); err == nil {
		t.Error("passband beyond Nyquist was accepted")
	}
}
