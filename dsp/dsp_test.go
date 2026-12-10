package dsp_test

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/dsp/window"
)

func ExampleNewSpectrumAnalyzer() {
	analyzer, err := dsp.NewSpectrumAnalyzer(4, window.Rectangular)
	if err != nil {
		panic(err)
	}
	// One full-scale cycle in the left channel and silence on the right.
	pcm := []dsp.Stereo{
		{1, 0},
		{0, 0},
		{-1, 0},
		{0, 0},
	}
	var left, right [3]float32
	analyzer.Spectrum(left[:], right[:], pcm)
	fmt.Printf("First harmonic: left %.1f, right %.1f\n", left[1], right[1])

	// Output: First harmonic: left 1.0, right 0.0
}

func ExampleNewDecimator() {
	decimator, err := dsp.NewDecimator(dsp.DecimationProfile{
		InputHz:    48000,
		OutputHz:   24000,
		PassbandHz: 6000,
	})
	if err != nil {
		panic(err)
	}
	// Keep the decimator and reuse output storage for subsequent PCM blocks.
	pcm := make([]dsp.Stereo, 8)
	output := make([]dsp.Stereo, len(pcm))
	n := decimator.Process(output, pcm)
	fmt.Printf("%d frames at %d Hz\n", n, decimator.OutputHz())

	// Output: 4 frames at 24000 Hz
}

func TestStereoSpectrumMatchesDFT(t *testing.T) {
	// Small transforms exercise scalar tails and the first mixed vector/tail size.
	for _, size := range []int{4, 8, 16, 64} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			testSpectrumAgainstDFT(t, size)
		})
	}
}

func TestStereoZeroPaddedSpectrumMatchesDFT(t *testing.T) {
	const inputSize, transformSize = 64, 128
	frames := make([]dsp.Stereo, inputSize)
	for index := range frames {
		phase := 2 * math.Pi * float64(index) / inputSize
		frames[index] = dsp.Stereo{
			float32(0.7*math.Sin(12.5*phase) + 0.1*math.Cos(3*phase)),
			float32(0.4*math.Cos(17.25*phase) - 0.2*math.Sin(5*phase)),
		}
	}
	for _, tc := range []struct {
		name          string
		window        window.GeneratorFunc
		center, depth float64
	}{
		{
			"Hann",
			window.PeriodicHann,
			0.5,
			0.5,
		},
		{
			"Hamming",
			window.PeriodicHamming,
			0.54,
			0.46,
		},
		{
			"Rectangular",
			window.Rectangular,
			1,
			0,
		},
		{
			"nil",
			nil,
			1,
			0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			analyzer, err := dsp.NewZeroPaddedSpectrumAnalyzer(inputSize, transformSize, tc.window)
			if err != nil {
				t.Fatal(err)
			}
			left, right := make([]float32, transformSize/2+1), make([]float32, transformSize/2+1)
			analyzer.Spectrum(left, right, frames)
			for channel, spectrum := range [][]float32{left, right} {
				for bin, got := range spectrum {
					var real, imag, weightSum float64
					for index, frame := range frames {
						weight := tc.center - tc.depth*math.Cos(2*math.Pi*float64(index)/inputSize)
						angle := -2 * math.Pi * float64(bin*index) / transformSize
						real += float64(frame[channel]) * weight * math.Cos(angle)
						imag += float64(frame[channel]) * weight * math.Sin(angle)
						weightSum += weight
					}
					want := math.Hypot(real, imag) / weightSum
					if bin != 0 && bin != transformSize/2 {
						want *= 2
					}
					if math.Abs(float64(got)-want) > 1e-6 {
						t.Errorf("channel %d bin %d amplitude = %.7f, want %.7f", channel, bin, got, want)
					}
				}
			}
		})
	}
}

func TestZeroPaddedSpectrumAnalyzerRejectsInvalidSizes(t *testing.T) {
	for _, sizes := range [][2]int{{0, 1024}, {1024, 512}, {4097, 4096}, {1024, 1000}, {1024, 131072}} {
		if _, err := dsp.NewZeroPaddedSpectrumAnalyzer(sizes[0], sizes[1], window.PeriodicHann); err == nil {
			t.Errorf("NewZeroPaddedSpectrumAnalyzer(%d, %d) succeeded, want invalid-size error", sizes[0], sizes[1])
		}
	}
}

func TestSpectrumAnalyzerRejectsInvalidWindows(t *testing.T) {
	constant := func(value float64) window.GeneratorFunc {
		return func(n int) window.Window { return slices.Repeat(window.Window{value}, n) }
	}
	for _, tc := range []struct {
		name   string
		window window.GeneratorFunc
	}{
		{
			"short",
			func(n int) window.Window { return window.Rectangular(n - 1) },
		},
		{
			"long",
			func(n int) window.Window { return window.Rectangular(n + 1) },
		},
		{
			"zero sum",
			constant(0),
		},
		{
			"negative sum",
			constant(-1),
		},
		{
			"NaN",
			constant(math.NaN()),
		},
		{
			"infinite",
			constant(math.Inf(1)),
		},
		{
			"vanishing sum",
			constant(1e-44),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := dsp.NewSpectrumAnalyzer(8, tc.window); err == nil {
				t.Error("NewSpectrumAnalyzer succeeded, want invalid-window error")
			}
		})
	}
}

func TestZeroPaddedSpectrumAnalyzerSupportsNonPowerOfTwoInput(t *testing.T) {
	const inputSize, transformSize, toneBin = 480, 1024, 64
	frames := make([]dsp.Stereo, inputSize)
	for index := range frames {
		amplitude := float32(math.Sin(2 * math.Pi * toneBin * float64(index) / transformSize))
		frames[index] = dsp.Stereo{amplitude, amplitude}
	}
	analyzer, err := dsp.NewZeroPaddedSpectrumAnalyzer(inputSize, transformSize, window.PeriodicHann)
	if err != nil {
		t.Fatal(err)
	}
	left, right := make([]float32, transformSize/2+1), make([]float32, transformSize/2+1)
	analyzer.Spectrum(left, right, frames)
	if math.Abs(float64(left[toneBin])-1) > 1e-5 || math.Abs(float64(right[toneBin])-1) > 1e-5 {
		t.Fatalf("480-sample tone magnitude = (%g, %g), want (1, 1)", left[toneBin], right[toneBin])
	}
}

func testSpectrumAgainstDFT(t *testing.T, size int) {
	t.Helper()
	frames := make([]dsp.Stereo, size)
	// Include channel-specific tones, DC and Nyquist, with different phases
	// to catch spectral leakage between channels packed into the same FFT.
	for i := range frames {
		phase := 2 * math.Pi * float64(i) / float64(size)
		frames[i][0] = float32(0.4*math.Sin(7*phase) + 0.1*math.Cos(9.25*phase) + 0.05)
		frames[i][1] = float32(0.6*math.Cos(11*phase+0.25) + 0.15*math.Cos(float64(size/2)*phase))
	}
	for _, tc := range []struct {
		name          string
		window        window.GeneratorFunc
		center, depth float64
	}{
		{
			"Hann",
			window.PeriodicHann,
			0.5,
			0.5,
		},
		{
			"Hamming",
			window.PeriodicHamming,
			0.54,
			0.46,
		},
		{
			"Rectangular",
			window.Rectangular,
			1,
			0,
		},
		{
			"nil",
			nil,
			1,
			0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			analyzer, err := dsp.NewSpectrumAnalyzer(size, tc.window)
			if err != nil {
				t.Fatal(err)
			}
			left, right := make([]float32, size/2+1), make([]float32, size/2+1)
			analyzer.Spectrum(left, right, frames)
			for channel, spectrum := range [][]float32{left, right} {
				for bin, got := range spectrum {
					var real, imag, weights float64
					for i, frame := range frames {
						weight := tc.center - tc.depth*math.Cos(2*math.Pi*float64(i)/float64(size))
						angle := -2 * math.Pi * float64(bin*i) / float64(size)
						real += float64(frame[channel]) * weight * math.Cos(angle)
						imag += float64(frame[channel]) * weight * math.Sin(angle)
						weights += weight
					}
					want := math.Hypot(real, imag) / weights
					if bin != 0 && bin != size/2 {
						want *= 2
					}
					if !(math.Abs(float64(got)-want) <= 1e-6) {
						t.Errorf("channel %d bin %d amplitude = %.7f, want %.7f", channel, bin, got, want)
					}
				}
			}
		})
	}
}

func TestDecimationKeepsAudioBandAndRejectsAliases(t *testing.T) {
	const inputRate, outputRate = 48000, 44100
	d, err := dsp.NewDecimator(dsp.DecimationProfile{
		InputHz:    inputRate,
		OutputHz:   outputRate,
		PassbandHz: 20000,
	})
	if err != nil {
		t.Fatal(err)
	}
	src, dst := make([]dsp.Stereo, 2*inputRate), make([]dsp.Stereo, 2*inputRate)
	for i := range src {
		angle := 2 * math.Pi * float64(i) / inputRate
		src[i] = dsp.Stereo{float32(math.Sin(20000 * angle)), float32(math.Sin(22050 * angle))}
	}
	n := 0
	// Use uneven blocks to check that the rate and phase stay correct across period boundaries.
	for i := 0; i < len(src); i += 257 {
		n += d.Process(dst[n:], src[i:min(i+257, len(src))])
	}
	if n != 2*outputRate || d.OutputHz() != outputRate {
		t.Fatalf(
			"produced %d frames at %d Hz, want %d frames at %d Hz",
			n,
			d.OutputHz(),
			2*outputRate,
			outputRate,
		)
	}
	var real, imag, aliasEnergy float64
	for i, frame := range dst[outputRate:n] {
		angle := 2 * math.Pi * 20000 * float64(i) / outputRate
		real += float64(frame[0]) * math.Cos(angle)
		imag += float64(frame[0]) * math.Sin(angle)
		aliasEnergy += float64(frame[1]) * float64(frame[1])
	}
	if gain := 2 * math.Hypot(real, imag) / outputRate; !(math.Abs(1-gain) <= 0.005) {
		t.Errorf("20 kHz passband gain = %.7f, want within 0.005 of 1", gain)
	}
	// Subtract the best fit sinusoid so gain alone cannot hide modulation
	// or phase jumps caused by fractional resampling.
	var residueEnergy float64
	for i, frame := range dst[outputRate:n] {
		angle := 2 * math.Pi * 20000 * float64(i) / outputRate
		want := 2 * (real*math.Cos(angle) + imag*math.Sin(angle)) / outputRate
		residue := float64(frame[0]) - want
		residueEnergy += residue * residue
	}
	if residueRMS := math.Sqrt(residueEnergy / outputRate); !(residueRMS <= 0.001) {
		t.Errorf("20 kHz non-tonal output RMS = %.7f, want at most 0.001", residueRMS)
	}
	if aliasRMS := math.Sqrt(aliasEnergy / outputRate); !(aliasRMS <= 0.001) {
		t.Errorf("22.05 kHz stopband edge output RMS = %.7f, want at most 0.001", aliasRMS)
	}
}

func TestDecimationPassbandMustFitOutputRate(t *testing.T) {
	for _, tc := range []struct {
		name             string
		output, passband int
	}{
		{
			"above input rate",
			96000,
			20000,
		},
		{
			"below passband",
			24000,
			20000,
		},
		{
			"no transition",
			40000,
			20000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := dsp.NewDecimator(dsp.DecimationProfile{
				InputHz:    48000,
				OutputHz:   tc.output,
				PassbandHz: tc.passband,
			}); err == nil {
				t.Fatal("accepted a rate that cannot preserve the requested passband")
			}
		})
	}
}

func TestResetReusesDecimatorForAnUnrelatedStream(t *testing.T) {
	profile := dsp.DecimationProfile{
		InputHz:    48000,
		OutputHz:   44100,
		PassbandHz: 20000,
	}
	reused, err := dsp.NewDecimator(profile)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := dsp.NewDecimator(profile)
	if err != nil {
		t.Fatal(err)
	}

	// End a previous stream part way through a resampling period.
	previous := tonePCM(729)
	reused.Process(previous, previous)
	reused.Reset()

	// The next stream should match a fresh instance, even with in-place output.
	src := tonePCM(503)
	want := make([]dsp.Stereo, len(src))
	want = want[:fresh.Process(want, src)]
	got := src[:reused.Process(src, src)]
	if !slices.Equal(got, want) {
		t.Fatalf(
			"reset decimator produced %d in-place frames that differ from %d fresh frames",
			len(got),
			len(want),
		)
	}
}

func tonePCM(size int) []dsp.Stereo {
	frames := make([]dsp.Stereo, size)
	for i := range frames {
		angle := 2 * math.Pi * float64(i) / 48000
		frames[i] = dsp.Stereo{
			float32(0.4*math.Sin(349*angle) + 0.2*math.Sin(18000*angle)),
			float32(0.6 * math.Sin(523*angle)),
		}
	}
	return frames
}
