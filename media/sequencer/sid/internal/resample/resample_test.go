package resample

import (
	"math"
	"math/rand/v2"
	"testing"
)

const (
	palHz  = 985248
	ntscHz = 1022727

	// Guarantees checked below, for every clock and output rate.
	maxRippleDB    = 0.01
	minRejectionDB = 80
)

var (
	clocks      = []int{palHz, ntscHz}
	outputRates = []int{8000, 11025, 22050, 32000, 44100, 48000, 88200, 96000, 192000}

	// amplitude is large enough that rounding the test tones to integers
	// leaves a noise floor far below the rejection being measured.
	amplitude = float64(1 << 24)
)

func tone(n, clock int, f, phase float64) []int32 {
	x := make([]int32, n)
	for i := range x {
		x[i] = int32(math.Round(amplitude * math.Sin(2*math.Pi*f*float64(i)/float64(clock)+phase)))
	}
	return x
}

// fit returns the amplitude and phase (as the sine/cosine split) of a
// sinusoid at f in y, skipping the first frames, by Hann-weighted correlation.
func fit(y []float32, rate, f float64, skip int) (amp, phase float64) {
	var sc, ss, n float64
	for i := skip; i < len(y); i++ {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i-skip)/float64(len(y)-skip))
		a := 2 * math.Pi * f * float64(i) / rate
		sc += w * float64(y[i]) * math.Cos(a)
		ss += w * float64(y[i]) * math.Sin(a)
		n += w
	}
	return 2 * math.Hypot(sc, ss) / n, math.Atan2(sc, ss)
}

func fold(f, rate float64) float64 {
	f = math.Mod(f, rate)
	if f > rate/2 {
		f = rate - f
	}
	return f
}

func newResampler(t testing.TB, clock, out int) *Resampler {
	t.Helper()
	r, err := New(Config{ClockHz: clock, OutputHz: out, Gain: 1 / amplitude})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPassbandIsFlat(t *testing.T) {
	for _, clock := range clocks {
		for _, out := range outputRates {
			t.Run("", func(t *testing.T) {
				t.Parallel()
				r := newResampler(t, clock, out)
				for k := 0; k <= 16; k++ {
					f := r.Passband() * float64(k) / 16
					if k == 0 {
						f = 50
					}
					r.Reset()
					y := r.Process(nil, tone(clock/4, clock, f, 0.3))
					got, _ := fit(y, float64(out), f, len(y)/10)
					if db := 20 * math.Log10(got); math.Abs(db) > maxRippleDB {
						t.Errorf("clock %d out %d: %.0f Hz is %.4f dB, want 0 dB within %v", clock, out, f, db, maxRippleDB)
					}
				}
			})
		}
	}
}

// Every tone that folds into the passband, by either stage, must come out
// at least minRejectionDB below its input level.
func TestAliasesAreRejected(t *testing.T) {
	for _, clock := range clocks {
		for _, out := range outputRates {
			t.Run("", func(t *testing.T) {
				t.Parallel()
				r := newResampler(t, clock, out)
				fp, fo := r.Passband(), float64(out)
				mid := float64(clock) / float64(r.Factor())
				var tested int
				for _, f := range []float64{
					fo/2 + 50, 0.6 * fo, fo - fp/2, fo + fp/2, 1.5 * fo, 2*fo - fp/3,
					mid - fp, mid - fp/2, mid - 100, mid + 100, mid + fp/2, mid + fp,
					2*mid - fp/2, 2*mid + fp/3, 3*mid - fp, 4*mid + fp/2, 7*mid - 1000,
				} {
					alias := fold(fold(f, mid), fo)
					if f >= float64(clock)/2 || alias > fp || math.Abs(alias-f) < 1 {
						continue
					}
					tested++
					r.Reset()
					y := r.Process(nil, tone(clock/4, clock, f, 0.3))
					got, _ := fit(y, fo, alias, len(y)/10)
					if db := 20 * math.Log10(got+1e-12); db > -minRejectionDB {
						t.Errorf("clock %d out %d: %.0f Hz aliases to %.0f Hz at %.1f dB, want below -%d dB",
							clock, out, f, alias, db, minRejectionDB)
					}
				}
				if tested < 3 {
					t.Fatalf("only %d aliasing tones fall in the passband", tested)
				}
			})
		}
	}
}

// A pulse wave is the SID's worst case: every harmonic up to half the
// clock is present. The passband harmonics must keep their level and the
// ones that fold into the passband must be gone.
func TestPulseWaveHarmonicsAndAliases(t *testing.T) {
	const period, width = 197, 61
	for _, clock := range clocks {
		for _, out := range []int{44100, 48000} {
			t.Run("", func(t *testing.T) {
				r := newResampler(t, clock, out)
				pulse := make([]int32, clock/2)
				for i := range pulse {
					if i%period < width {
						pulse[i] = 20000
					}
				}
				r.Reset()
				y := r.Process(nil, pulse)
				fo, fp := float64(out), r.Passband()
				mid := float64(clock) / float64(r.Factor())
				f0 := float64(clock) / period
				skip := len(y) / 10
				// Amplitude of harmonic h of the sampled pulse train.
				level := func(h int) float64 {
					x := math.Sin(math.Pi*float64(h*width)/period) / (period * math.Sin(math.Pi*float64(h)/period))
					return 2 * 20000 * math.Abs(x) / amplitude
				}
				legit := []float64{0}
				for h := 1; float64(h)*f0 <= fp; h++ {
					legit = append(legit, float64(h)*f0)
					got, _ := fit(y, fo, float64(h)*f0, skip)
					if db := 20 * math.Log10(got/level(h)); math.Abs(db) > maxRippleDB {
						t.Errorf("clock %d out %d: harmonic %d is %.4f dB off", clock, out, h, db)
					}
				}
				var checked int
				for h := 1; h < period/2; h++ {
					f := float64(h) * f0
					if f <= fp {
						continue
					}
					alias := fold(fold(f, mid), fo)
					near := false
					for _, l := range legit {
						near = near || math.Abs(alias-l) < 300
					}
					if alias > fp || near || level(h) == 0 {
						continue
					}
					checked++
					got, _ := fit(y, fo, alias, skip)
					if db := 20 * math.Log10(got/level(h)+1e-12); db > -minRejectionDB {
						t.Errorf("clock %d out %d: harmonic %d (%.0f Hz) leaves %.1f dB at %.0f Hz", clock, out, h, f, db, alias)
					}
				}
				if checked < 10 {
					t.Fatalf("only %d aliasing harmonics were checked", checked)
				}
			})
		}
	}
}

func TestDelayMatchesMeasuredPhase(t *testing.T) {
	for _, clock := range clocks {
		for _, out := range outputRates {
			r := newResampler(t, clock, out)
			const f = 1000.0
			y := r.Process(nil, tone(clock/4, clock, f, 0))
			// Output k is the input at k*clock/out clock cycles, delayed by
			// Delay output frames: sin(2*pi*f*(k-Delay)/out).
			var sc, ss float64
			for k := len(y) / 10; k < len(y); k++ {
				arg := 2 * math.Pi * f * (float64(k) - r.Delay()) / float64(out)
				sc += float64(y[k]) * math.Cos(arg)
				ss += float64(y[k]) * math.Sin(arg)
			}
			// A delay error d frames shows as quadrature of 2*pi*f*d/out.
			if err := math.Abs(sc/ss) * float64(out) / (2 * math.Pi * f); err > 0.01 {
				t.Errorf("clock %d out %d: reported delay %.3f frames is off by %.4f frames", clock, out, r.Delay(), err)
			}
		}
	}
}

func randomChips(n, chips int, seed uint64) [][]int32 {
	rng := rand.New(rand.NewPCG(seed, 11))
	out := make([][]int32, chips)
	for c := range out {
		out[c] = make([]int32, n)
		for i := range out[c] {
			out[c][i] = int32(rng.IntN(47000)) - 23500
		}
	}
	return out
}

func process(r *Resampler, chips [][]int32, sizes *rand.Rand) []float32 {
	var dst []float32
	for pos := 0; pos < len(chips[0]); {
		n := len(chips[0]) - pos
		if sizes != nil {
			n = min(n, 1+sizes.IntN(5000))
		}
		part := make([][]int32, len(chips))
		for c := range chips {
			part[c] = chips[c][pos : pos+n]
		}
		dst = r.Process(dst, part...)
		pos += n
	}
	return dst
}

func TestOutputIgnoresChunking(t *testing.T) {
	chips := randomChips(300000, 3, 1)
	for _, clock := range clocks {
		for _, out := range []int{8000, 44100, 48000, 192000} {
			want := process(newResampler(t, clock, out), chips, nil)
			got := process(newResampler(t, clock, out), chips, rand.New(rand.NewPCG(5, uint64(out))))
			if len(got) != len(want) {
				t.Fatalf("clock %d out %d: %d frames in chunks, %d in one call", clock, out, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("clock %d out %d: frame %d is %v in chunks, %v in one call", clock, out, i, got[i], want[i])
				}
			}
		}
	}
}

func TestOutputLengthTracksClock(t *testing.T) {
	for _, clock := range clocks {
		for _, out := range outputRates {
			n := 3*clock + 12345
			got := len(newResampler(t, clock, out).Process(nil, make([]int32, n)))
			// The stream advances exactly out/clock frames per input.
			want := (n*out + clock - 1) / clock
			if got < want-1 || got > want {
				t.Errorf("clock %d out %d: %d frames for %d cycles, want %d", clock, out, got, n, want)
			}
		}
	}
}

func TestMixEqualsSummedInput(t *testing.T) {
	chips := randomChips(100000, 3, 2)
	sum := make([]int32, len(chips[0]))
	for _, c := range chips {
		for i, x := range c {
			sum[i] += x
		}
	}
	mixed := newResampler(t, palHz, 48000).Process(nil, chips...)
	single := newResampler(t, palHz, 48000).Process(nil, sum)
	if len(mixed) != len(single) {
		t.Fatalf("%d mixed frames, %d summed frames", len(mixed), len(single))
	}
	for i := range single {
		if mixed[i] != single[i] {
			t.Fatalf("frame %d: mixed %v, summed %v", i, mixed[i], single[i])
		}
	}
}

// A seek runs the emulation without output, then restarts the filter. The
// stream after Reset must be exactly the stream of a new resampler.
func TestResetMakesSeekRestartClean(t *testing.T) {
	skipped := randomChips(200000, 1, 3)
	chips := randomChips(150000, 1, 4)
	for _, out := range []int{44100, 48000} {
		r := newResampler(t, ntscHz, out)
		r.Process(nil, skipped...)
		r.Reset()
		got := r.Process(nil, chips...)
		want := newResampler(t, ntscHz, out).Process(nil, chips...)
		if len(got) != len(want) {
			t.Fatalf("out %d: %d frames after reset, want %d", out, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("out %d: frame %d is %v after reset, want %v", out, i, got[i], want[i])
			}
		}
	}
}

func TestGainScalesOutput(t *testing.T) {
	x := make([]int32, 200000)
	for i := range x {
		x[i] = 20000
	}
	for _, tc := range []struct{ gain, want float64 }{{0, 20000.0 / 32768}, {2.0 / 20000, 2}} {
		r, err := New(Config{ClockHz: palHz, OutputHz: 48000, Gain: tc.gain})
		if err != nil {
			t.Fatal(err)
		}
		y := r.Process(nil, x)
		if got := float64(y[len(y)-1]); math.Abs(got-tc.want) > 1e-5 {
			t.Errorf("gain %v: constant input settles at %v, want %v", tc.gain, got, tc.want)
		}
	}
}

func TestNewRejectsUnsupportedConfigs(t *testing.T) {
	for _, cfg := range []Config{
		{ClockHz: palHz, OutputHz: MinOutputHz - 1},
		{ClockHz: palHz, OutputHz: MaxOutputHz + 1},
		{ClockHz: 100000, OutputHz: 48000},
		{ClockHz: palHz, OutputHz: 48000, Gain: -1},
		{ClockHz: palHz, OutputHz: 48000, Gain: math.NaN()},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%+v was accepted", cfg)
		}
	}
}

func TestProcessRejectsRaggedChips(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("chip streams of different lengths were accepted")
		}
	}()
	newResampler(t, palHz, 48000).Process(nil, make([]int32, 10), make([]int32, 11))
}

func BenchmarkProcess(b *testing.B) {
	chips := randomChips(1<<16, 1, 9)
	for _, clock := range clocks {
		for _, out := range []int{44100, 48000} {
			name := "pal"
			if clock == ntscHz {
				name = "ntsc"
			}
			b.Run(name+"/"+map[int]string{44100: "44100", 48000: "48000"}[out], func(b *testing.B) {
				r := newResampler(b, clock, out)
				dst := make([]float32, 0, 1<<14)
				for b.Loop() {
					dst = r.Process(dst[:0], chips...)
				}
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(len(chips[0])), "ns/sample")
			})
		}
	}
}
