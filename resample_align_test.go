package audio_test

import (
	"errors"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

// The tests in this file hold the exact delay and the fractional offset of
// ResampleSourceWith to a fitted tone. A tone of f Hz through a linear-phase
// filter is the same tone, delayed by the filter's group delay, so the phase
// of a least-squares fit gives the time of every output frame without a
// reference output (Oppenheim and Schafer, Discrete-Time Signal Processing,
// section 5.1.2, on group delay; a symmetric FIR filter has a constant group
// delay of half its length, section 5.7.3).

const (
	alignToneHz    = 997
	alignFitSize   = 4096
	alignTolerance = 1e-6 // input frames
)

// alignRates are the rates the player plays, 8 kHz to 768 kHz.
var alignRates = []int{
	8_000, 11_025, 16_000, 22_050, 24_000, 32_000, 44_100, 48_000,
	88_200, 96_000, 176_400, 192_000, 352_800, 384_000, 705_600, 768_000,
}

// alignPairs returns every pair of alignRates, equal rates included, whose
// ratio is 18 or less.
func alignPairs() [][2]int {
	var pairs [][2]int
	for _, in := range alignRates {
		for _, out := range alignRates {
			if max(in, out) <= 18*min(in, out) {
				pairs = append(pairs, [2]int{in, out})
			}
		}
	}
	return pairs
}

// resampleWith runs a tone through ResampleSourceWith and returns the whole
// output.
func resampleWith(t *testing.T, in, out int, input []float64, options audio.ResampleOptions) []float64 {
	t.Helper()
	source := &resampleInput[float64]{format: hifiFormat(in, 64, audio.FloatPCM), data: audio.Buffer[float64]{input}, step: 3001, terminal: io.EOF}
	adapted, err := audio.ResampleSourceWith[float64](source, out, options)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readResampled(t, adapted, 4093)
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return got[0]
}

// toneTime returns the input time, in input frames, at which output frame 0
// of a 997 Hz tone through the filter sits, with no delay: the fitted phase
// of y[k] = A*sin(2*pi*f*(t0 + k*in/out)/in) gives t0 modulo one period.
// near picks the period.
func toneTime(t *testing.T, in, out int, options audio.ResampleOptions, near float64) (time, amplitude float64) {
	t.Helper()
	skip := settleFrames(in, out)
	n := int(math.Ceil(float64(skip+alignFitSize+16)*float64(in)/float64(out))) + 2
	input := toneAt(n, alignToneHz, float64(in), hifiToneLevel)
	got := resampleWith(t, in, out, input, options)
	if len(got) < skip+alignFitSize {
		t.Fatalf("only %d frames", len(got))
	}
	amplitude, phase := fitSine(got[skip:skip+alignFitSize], alignToneHz, float64(out))
	period := float64(in) / alignToneHz
	// The fit starts at output frame skip.
	time = phase/(2*math.Pi)*period - float64(skip)*float64(in)/float64(out)
	time += math.Round((near-time)/period) * period
	return time, amplitude
}

// Acceptance 1 of the player's request: for every pair from 8 kHz to 768 kHz
// with a ratio of 18 or less, the fitted tone lies at the delay that
// ResampleDelayRat reports, within 1e-6 input frames.
func TestResampleDelayRatMatchesToneFit(t *testing.T) {
	for _, pair := range alignPairs() {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			num, den, err := audio.ResampleDelayRat(in, out)
			if err != nil {
				t.Fatal(err)
			}
			delay := float64(num) / float64(den)
			// Output frame 0 shows the input at time minus the delay.
			got, _ := toneTime(t, in, out, audio.ResampleOptions{}, -delay)
			t.Logf("delay %d/%d, error %.2g input frames", num, den, math.Abs(-got-delay))
			if math.Abs(-got-delay) > alignTolerance {
				t.Errorf("ResampleDelayRat = %d/%d = %.9f, fitted tone at %.9f input frames", num, den, delay, -got)
			}
		})
	}
}

// Acceptance 2: an offset of n/1000 input frames moves the fitted tone by
// exactly that time, within 1e-6 input frames. The gain stays within 1e-6 dB:
// the rows of the polyphase table differ slightly in gain inside the 0.001
// dB passband ripple, and an offset selects other rows.
// The sweep covers one and two stages, in both directions, and equal rates.
func TestResampleSourceWithOffsetMovesTone(t *testing.T) {
	step := 7 // BEATGLOW_RESAMPLE_SWEEP runs every n.
	switch {
	case sweepEnabled():
		step = 1
	case testing.Short():
		step = 37
	}
	for _, pair := range [][2]int{
		{44_100, 48_000}, {48_000, 44_100}, {44_100, 192_000}, {192_000, 44_100},
		{96_000, 192_000}, {192_000, 192_000}, {44_100, 768_000},
	} {
		in, out := pair[0], pair[1]
		t.Run(pairName(in, out), func(t *testing.T) {
			t.Parallel()
			num, den, err := audio.ResampleDelayRat(in, out)
			if err != nil {
				t.Fatal(err)
			}
			delay := float64(num) / float64(den)
			base, gain := toneTime(t, in, out, audio.ResampleOptions{}, -delay)
			var worst, worstDB float64
			defer func() { t.Logf("worst shift error %.2g input frames, gain %.2g dB", worst, worstDB) }()
			for n := 0; n < 1000; n += step {
				got, amplitude := toneTime(t, in, out, audio.ResampleOptions{OffsetNum: int64(n), OffsetDen: 1000}, base+float64(n)/1000)
				worst = max(worst, math.Abs(got-base-float64(n)/1000))
				worstDB = max(worstDB, math.Abs(20*math.Log10(amplitude/gain)))
				if math.Abs(got-base-float64(n)/1000) > alignTolerance {
					t.Fatalf("offset %d/1000: tone moved by %.9f input frames", n, got-base)
				}
				if db := 20 * math.Log10(amplitude/gain); math.Abs(db) > 1e-6 {
					t.Fatalf("offset %d/1000: gain changed by %g dB", n, db)
				}
			}
		})
	}
}

// Images and aliases stay at least 140 dB down with an offset, as without.
func TestResampleSourceWithOffsetKeepsRejection(t *testing.T) {
	for _, pair := range [][2]int{{44_100, 48_000}, {44_100, 192_000}, {192_000, 44_100}, {96_000, 96_000}} {
		in, out := pair[0], pair[1]
		for _, f := range []float64{1_000, 19_000} {
			t.Run(fmt.Sprintf("%s_%.0f_Hz", pairName(in, out), f), func(t *testing.T) {
				t.Parallel()
				skip := settleFrames(in, out)
				input := toneAt(toneFrames(in, out, skip), f, float64(in), hifiToneLevel)
				got := resampleWith(t, in, out, input, audio.ResampleOptions{OffsetNum: 333, OffsetDen: 1000})
				db, bin := spurDBr(powerSpectrum(got[skip : skip+hifiFFTSize]))
				if db > rejectionDB {
					t.Errorf("spur %.1f dBr at %.0f Hz, want at most %d", db, float64(bin)*float64(out)/hifiFFTSize, rejectionDB)
				}
			})
		}
	}
}

func TestResampleSourceWithEdges(t *testing.T) {
	source := &resampleInput[float64]{format: hifiFormat(48_000, 64, audio.FloatPCM), data: audio.Buffer[float64]{make([]float64, 10)}, terminal: io.EOF}
	for _, options := range []audio.ResampleOptions{{OffsetNum: -1, OffsetDen: 2}, {OffsetNum: 1}, {OffsetNum: 1, OffsetDen: 1 << 33}} {
		if _, err := audio.ResampleSourceWith[float64](source, 44_100, options); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("offset %d/%d: error %v, want ErrFormat", options.OffsetNum, options.OffsetDen, err)
		}
	}
	// At equal rates ResampleSourceWith filters, unlike ResampleSource.
	same, err := audio.ResampleSourceWith[float64](source, 48_000, audio.ResampleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if same == audio.Source[float64](source) {
		t.Error("ResampleSourceWith returned its source at equal rates")
	}
	if num, den, err := audio.ResampleDelayRat(48_000, 48_000); err != nil || num <= 0 || den != 1 {
		t.Errorf("ResampleDelayRat(48000, 48000) = %d/%d, %v; want the filter's delay", num, den, err)
	}
}
