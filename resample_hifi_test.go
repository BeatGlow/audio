package audio_test

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/fourier"
)

// The tests in this file hold ResampleSource to the hi-fi bar: flat and
// linear-phase to 20 kHz, at least 140 dB of image and alias rejection, and
// THD+N of -140 dB. They measure with a pure tone and an FFT, a method that
// needs no reference output: the expected gain, phase and spectrum of the
// result are known from the input. The tones go through the public adapter in
// float64 so that only the filter limits the result.

const (
	hifiFFTSize       = 1 << 16
	rejectionDB       = -140
	passbandTolDB     = 0.001
	hifiToneLevel     = 0.5
	phaseToleranceRad = 1e-4
)

var hifiRates = []int{44_100, 48_000, 88_200, 96_000, 176_400, 192_000, 352_800, 384_000}
var hifiOutputs = []int{44_100, 48_000, 88_200, 96_000, 176_400, 192_000}

// hifiTones are the test tones in hertz, from the bottom to the top of the
// 44.1 kHz passband.
var hifiTones = []float64{20, 100, 1_000, 5_000, 10_000, 15_000, 19_000, 19_900, 20_000}

// blackmanHarris7 holds the coefficients of the minimum 7-term
// Blackman-Harris window from Albrecht, "A family of cosine-sum windows for
// high-resolution measurements", Proc. IEEE ICASSP 2001, with sidelobes
// below -180 dB, so that the measurement does not leak into the floor.
var blackmanHarris7 = [7]float64{
	0.27105140069342, 0.43329793923448, 0.21812299954311, 0.06592544638803,
	0.01081174209837, 0.00077658482522, 0.00001388721735,
}

// sweepEnabled reports whether the full 48 pair sweep should run. The
// default run covers the pairs that exercise each kind of ratio.
func sweepEnabled() bool { return os.Getenv("BEATGLOW_RESAMPLE_SWEEP") != "" }

// representative lists the pairs run by default: the hard ratios with many
// phases, integer ratios, a decimation by a large ratio and both directions
// between the 44.1 and 48 kHz families.
var representative = [][2]int{
	{44_100, 192_000}, {44_100, 48_000}, {48_000, 44_100}, {192_000, 44_100},
	{96_000, 192_000}, {88_200, 176_400}, {384_000, 48_000}, {352_800, 192_000},
	// The outputs of DACs that take 384 and 768 kHz.
	{44_100, 384_000}, {44_100, 768_000}, {96_000, 384_000}, {96_000, 768_000},
}

func hifiPairs() [][2]int {
	if !sweepEnabled() {
		return representative
	}
	var pairs [][2]int
	for _, in := range hifiRates {
		for _, out := range hifiOutputs {
			if in != out {
				pairs = append(pairs, [2]int{in, out})
			}
		}
	}
	for _, in := range []int{44_100, 48_000, 88_200, 96_000} {
		for _, out := range []int{384_000, 768_000} {
			pairs = append(pairs, [2]int{in, out})
		}
	}
	return pairs
}

func hifiFormat(rate int, bits int, kind audio.Kind) audio.Format {
	return audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.Mono},
		Encoding: audio.Encoding{Kind: kind, Bits: bits},
	}
}

// resampleAll runs the input through ResampleSource with uneven read sizes
// and returns the whole output.
func resampleAll[T audio.Sample](t *testing.T, format audio.Format, input []T, outputHz int) []T {
	t.Helper()
	source := &resampleInput[T]{format: format, data: audio.Buffer[T]{input}, step: 3001, terminal: io.EOF}
	adapted, err := audio.ResampleSource(source, outputHz)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readResampled(t, adapted, 4093)
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return got[0]
}

// settleFrames bounds the output frames the filter needs to settle: its
// length is under 230 frames at the lower rate, plus a margin.
func settleFrames(in, out int) int {
	lower := min(in, out)
	return 240*out/lower + 64
}

// toneFrames returns enough input frames for settle+size output frames.
func toneFrames(in, out, skip int) int {
	return int(math.Ceil(float64(skip+hifiFFTSize+16)*float64(in)/float64(out))) + 2
}

// toneAt returns n samples of amplitude*sin(2*pi*f*i/rate + phase).
func toneAt(n int, f, rate, amplitude float64) []float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = amplitude * math.Sin(2*math.Pi*f*float64(i)/rate)
	}
	return x
}

// fitSine returns the amplitude and the phase of the sinusoid of frequency
// f in y by least squares with a free offset, so that a partial cycle at 20 Hz
// does not bias the gain. The phase is that of sin(2*pi*f*i/rate + phase).
func fitSine(y []float64, f, rate float64) (amplitude, phase float64) {
	var scc, sss, scs, sc, ss, sy, syc, sys float64
	n := float64(len(y))
	for i, v := range y {
		a := 2 * math.Pi * f * float64(i) / rate
		c, s := math.Cos(a), math.Sin(a)
		scc += c * c
		sss += s * s
		scs += c * s
		sc += c
		ss += s
		sy += v
		syc += v * c
		sys += v * s
	}
	// Solve the normal equations of v = p*c + q*s + o by Cramer's rule.
	m := [3][3]float64{{scc, scs, sc}, {scs, sss, ss}, {sc, ss, n}}
	rhs := [3]float64{syc, sys, sy}
	det := det3(m)
	solve := func(col int) float64 {
		k := m
		for r := range k {
			k[r][col] = rhs[r]
		}
		return det3(k) / det
	}
	p, q := solve(0), solve(1)
	// p*cos + q*sin = amplitude*sin(a + phase).
	return math.Hypot(p, q), math.Atan2(p, q)
}

func det3(m [3][3]float64) float64 {
	return m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) -
		m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) +
		m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
}

// powerSpectrum returns the one-sided power of x under the 7-term window.
func powerSpectrum(x []float64) []float64 {
	n := len(x)
	data := make([]complex128, n)
	for i, v := range x {
		var w float64
		for k, a := range blackmanHarris7 {
			sign := 1.0
			if k%2 == 1 {
				sign = -1
			}
			w += sign * a * math.Cos(2*math.Pi*float64(k*i)/float64(n))
		}
		data[i] = complex(v*w, 0)
	}
	spec := fourier.FFT(data)
	power := make([]float64, n/2+1)
	for i := range power {
		power[i] = real(spec[i])*real(spec[i]) + imag(spec[i])*imag(spec[i])
	}
	return power
}

// lobeBins is the half width of the main lobe of the 7-term window in bins, one per term plus one.
const lobeBins = 8

// spurDBr returns the strongest bin outside the main lobe of the tone, in dB
// relative to the tone's peak bin, and the bin where it lies.
func spurDBr(power []float64) (dB float64, bin int) {
	peak := 0
	for i, p := range power {
		if p > power[peak] {
			peak = i
		}
	}
	var worst float64
	for i, p := range power {
		if i >= peak-lobeBins && i <= peak+lobeBins {
			continue
		}
		if p > worst {
			worst, bin = p, i
		}
	}
	return 10 * math.Log10(worst/power[peak]), bin
}

// thdnDB returns the power outside the tone's main lobe relative to the power
// inside it, in dB. The 7-term window has a power equivalent bandwidth that
// is the same for both, so the ratio needs no correction.
func thdnDB(power []float64) float64 {
	peak := 0
	for i, p := range power {
		if p > power[peak] {
			peak = i
		}
	}
	var tone, rest float64
	for i, p := range power {
		if i >= peak-lobeBins && i <= peak+lobeBins {
			tone += p
		} else {
			rest += p
		}
	}
	return 10 * math.Log10(rest/tone)
}

type toneResult struct {
	gainDB, phaseRad, spurDB float64
	spurHz                   float64
}

// measureTone resamples a tone and analyses the settled tail.
func measureTone(t *testing.T, in, out int, f float64) toneResult {
	t.Helper()
	skip := settleFrames(in, out)
	input := toneAt(toneFrames(in, out, skip), f, float64(in), hifiToneLevel)
	got := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), input, out)
	if len(got) < skip+hifiFFTSize {
		t.Fatalf("%d to %d Hz: only %d frames", in, out, len(got))
	}
	tail := got[skip : skip+hifiFFTSize]
	amplitude, phase := fitSine(tail, f, float64(out))
	db, bin := spurDBr(powerSpectrum(tail))
	return toneResult{
		gainDB:   20 * math.Log10(amplitude/hifiToneLevel),
		phaseRad: phase - 2*math.Pi*f*float64(skip)/float64(out),
		spurDB:   db,
		spurHz:   float64(bin) * float64(out) / hifiFFTSize,
	}
}

// delayFrames returns the group delay of the adapter in input frames, found
// as the centroid of the impulse response. A symmetric filter sampled
// above twice its band edge has its centroid at the center of symmetry, and
// aliasing moves it by less than the stopband level.
func delayFrames(t *testing.T, in, out int) float64 {
	t.Helper()
	n := 1200 * in / min(in, out)
	input := make([]float64, n)
	input[0] = 1
	got := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), input, out)
	var sum, moment float64
	for k, v := range got {
		sum += v
		moment += v * float64(k)
	}
	return moment / sum * float64(in) / float64(out)
}

func pairName(in, out int) string { return fmt.Sprintf("%d_to_%d", in, out) }

// Acceptance 1: flat within 0.001 dB from 20 Hz to 20 kHz for every pair
// whose lower rate is at least 44.1 kHz, and linear phase.
func TestResampleSourcePassbandFlatAndLinearPhase(t *testing.T) {
	for _, pair := range hifiPairs() {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			delay := delayFrames(t, in, out)
			var worstGain, worstPhase float64
			for _, f := range hifiTones {
				r := measureTone(t, in, out, f)
				worstGain = max(worstGain, math.Abs(r.gainDB))
				if math.Abs(r.gainDB) > passbandTolDB {
					t.Errorf("%g Hz: gain %+.6f dB, want within %g dB", f, r.gainDB, passbandTolDB)
				}
				// A pure delay d input frames shifts the phase of the
				// sine by -2*pi*f*d/in. Compare modulo a full turn.
				want := -2 * math.Pi * f * delay / float64(in)
				diff := math.Remainder(r.phaseRad-want, 2*math.Pi)
				// The centroid is good to about 1e-6 frames, so the phase
				// of 20 kHz is determined to a few microradians.
				worstPhase = max(worstPhase, math.Abs(diff))
				if math.Abs(diff) > phaseToleranceRad {
					t.Errorf("%g Hz: phase differs from a pure %.4f frame delay by %g rad", f, delay, diff)
				}
			}
			t.Logf("worst gain error %.6f dB, worst phase error %.2e rad, delay %.4f input frames", worstGain, worstPhase, delay)
		})
	}
}

// Acceptance 2: every image and alias of a tone from 20 Hz to 20 kHz is at
// least 140 dB below the tone. The ratios with many phases are included.
func TestResampleSourceImageAndAliasRejection(t *testing.T) {
	for _, pair := range hifiPairs() {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			worst, worstHz, worstTone := math.Inf(-1), 0.0, 0.0
			for _, f := range hifiTones {
				r := measureTone(t, in, out, f)
				if r.spurDB > worst {
					worst, worstHz, worstTone = r.spurDB, r.spurHz, f
				}
			}
			t.Logf("worst spur %.1f dBr at %.0f Hz for a %.0f Hz tone", worst, worstHz, worstTone)
			if worst > rejectionDB {
				t.Errorf("spur %.1f dBr at %.0f Hz for a %.0f Hz tone, want at most %d", worst, worstHz, worstTone, rejectionDB)
			}
		})
	}
}

// Alias rejection of inputs above the output Nyquist frequency: a tone from
// the output Nyquist frequency up to the input Nyquist frequency folds
// into the output band and must be 140 dB down.
func TestResampleSourceRejectsTonesAboveOutputNyquist(t *testing.T) {
	for _, pair := range hifiPairs() {
		in, out := pair[0], pair[1]
		if in <= out {
			continue
		}
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			nyquist := float64(out) / 2
			skip := settleFrames(in, out)
			worst := math.Inf(-1)
			var worstTone float64
			for _, ratio := range []float64{1.0001, 1.01, 1.1, 1.5, 2.3, 3.7} {
				f := nyquist * ratio
				if f >= float64(in)/2 {
					continue
				}
				input := toneAt(toneFrames(in, out, skip), f, float64(in), hifiToneLevel)
				got := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), input, out)
				tail := got[skip : skip+hifiFFTSize]
				var sum float64
				for _, v := range tail {
					sum += v * v
				}
				// Level relative to a full amplitude tone (rms 0.5/sqrt 2).
				db := 10 * math.Log10(sum/float64(len(tail))/(hifiToneLevel*hifiToneLevel/2))
				if db > worst {
					worst, worstTone = db, f
				}
			}
			t.Logf("worst alias %.1f dBr for a %.0f Hz tone", worst, worstTone)
			if worst > rejectionDB {
				t.Errorf("alias %.1f dBr for a %.0f Hz tone, want at most %d", worst, worstTone, rejectionDB)
			}
		})
	}
}

// Acceptance 3: THD+N of a 1 kHz tone at -1 dBFS, through the 32-bit integer
// rounding path of the adapter as well as float32 and float64 streams.
func TestResampleSourceTHDPlusN(t *testing.T) {
	const level = 0.8912509381337456 // -1 dBFS
	for _, pair := range hifiPairs() {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			skip := settleFrames(in, out)
			n := toneFrames(in, out, skip)
			tone := toneAt(n, 1000, float64(in), level)
			floatOut := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), tone, out)
			ints := make([]int32, n)
			for i, v := range tone {
				ints[i] = int32(math.Round(v * (1 << 31)))
			}
			intOut := resampleAll(t, hifiFormat(in, 32, audio.SignedPCM), ints, out)
			scaled := make([]float64, hifiFFTSize)
			for i := range scaled {
				scaled[i] = float64(intOut[skip+i]) / (1 << 31)
			}
			floats := make([]float32, n)
			for i, v := range tone {
				floats[i] = float32(v)
			}
			float32Out := resampleAll(t, hifiFormat(in, 32, audio.FloatPCM), floats, out)
			widened := make([]float64, hifiFFTSize)
			for i := range widened {
				widened[i] = float64(float32Out[skip+i])
			}
			for name, tail := range map[string][]float64{
				"float64": floatOut[skip : skip+hifiFFTSize],
				"float32": widened,
				"int32":   scaled,
			} {
				got := thdnDB(powerSpectrum(tail))
				t.Logf("%s THD+N %.1f dB", name, got)
				if got > rejectionDB {
					t.Errorf("%s THD+N %.1f dB, want at most %d", name, got, rejectionDB)
				}
			}
		})
	}
}

// -3 dB point and stopband edge (acceptance 4). The gain of a tone is
// measured at many frequencies near the band edge.
func TestResampleSourceTransitionBand(t *testing.T) {
	for _, pair := range [][2]int{{44_100, 192_000}, {192_000, 44_100}, {44_100, 48_000}, {96_000, 48_000}} {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			lower := float64(min(in, out))
			nyquist := lower / 2
			// The -3 dB point scales with the lower rate: 20.5 kHz at 44.1.
			floor := 20_500 * lower / 44_100
			// The gain falls monotonically through the transition, so bisect.
			lo, hi := 0.40*lower, nyquist
			for range 14 {
				mid := (lo + hi) / 2
				if measureToneGain(t, in, out, mid) > -3 {
					lo = mid
				} else {
					hi = mid
				}
			}
			minus3 := lo
			t.Logf("-3 dB point: %.0f Hz (floor %.0f Hz)", minus3, floor)
			if minus3 < floor {
				t.Errorf("-3 dB point %.0f Hz is below %.0f Hz", minus3, floor)
			}
			// Full stopband attenuation at the lower Nyquist frequency.
			if in > out {
				skip := settleFrames(in, out)
				f := nyquist * 1.00001
				input := toneAt(toneFrames(in, out, skip), f, float64(in), hifiToneLevel)
				got := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), input, out)
				amp, _ := fitSine(got[skip:skip+hifiFFTSize], nyquist*0.99999, float64(out))
				// The alias of the tone lies just below the output Nyquist.
				db := 20 * math.Log10(amp/hifiToneLevel)
				if db > rejectionDB {
					t.Errorf("gain at the lower Nyquist frequency %.1f dB, want at most %d", db, rejectionDB)
				}
			}
		})
	}
}

// measureToneGain returns the gain in dB of the tone at f. Tones above the
// output Nyquist frequency are not measured at the output rate, so f must be
// below the lower of the two Nyquist frequencies.
func measureToneGain(t *testing.T, in, out int, f float64) float64 {
	t.Helper()
	skip := settleFrames(in, out)
	input := toneAt(toneFrames(in, out, skip), f, float64(in), hifiToneLevel)
	got := resampleAll(t, hifiFormat(in, 64, audio.FloatPCM), input, out)
	amplitude, _ := fitSine(got[skip:skip+hifiFFTSize], f, float64(out))
	return 20 * math.Log10(amplitude/hifiToneLevel)
}

// ResampleDelay reports the delay the impulse response of ResampleSource
// shows: its centroid, in input frames, is within half a frame of the
// reported delay, since the two-stage delay is rounded to a whole frame.
func TestResampleDelayMatchesImpulseCentroid(t *testing.T) {
	for _, pair := range hifiPairs() {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			got, err := audio.ResampleDelay(in, out)
			if err != nil {
				t.Fatal(err)
			}
			measured := delayFrames(t, in, out)
			if math.Abs(float64(got)-measured) > 0.5 {
				t.Errorf("ResampleDelay = %d, impulse centroid at %.4f input frames", got, measured)
			}
		})
	}
}

func TestResampleDelayEdges(t *testing.T) {
	if got, err := audio.ResampleDelay(48_000, 48_000); err != nil || got != 0 {
		t.Errorf("ResampleDelay(48000, 48000) = %d, %v; want 0, nil", got, err)
	}
	for _, rates := range [][2]int{{0, 48_000}, {48_000, -1}} {
		if _, err := audio.ResampleDelay(rates[0], rates[1]); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("ResampleDelay(%d, %d) error = %v, want ErrFormat", rates[0], rates[1], err)
		}
	}
}
