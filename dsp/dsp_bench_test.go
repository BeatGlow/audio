package dsp_test

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio/dsp"
)

func BenchmarkStereoSpectrum(b *testing.B) {
	for _, size := range []int{16, 2048, 4096, 8192} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			fft, err := dsp.NewFFT(size, dsp.Hann)
			if err != nil {
				b.Fatal(err)
			}
			src := tonePCM(size)
			left, right := make([]float32, size/2+1), make([]float32, size/2+1)
			b.ReportAllocs()
			b.SetBytes(int64(size) * 8)
			for b.Loop() {
				fft.Spectrum(left, right, src)
			}
		})
	}
}

func BenchmarkStereoSpectrumZeroPadded(b *testing.B) {
	const inputSize, transformSize = 4096, 8192
	fft, err := dsp.NewZeroPaddedFFT(inputSize, transformSize, dsp.Hann)
	if err != nil {
		b.Fatal(err)
	}
	src := tonePCM(inputSize)
	left, right := make([]float32, transformSize/2+1), make([]float32, transformSize/2+1)
	b.ReportAllocs()
	b.SetBytes(int64(inputSize) * 8)
	for b.Loop() {
		fft.Spectrum(left, right, src)
	}
}

// BenchmarkSpectrumWindows uses the display's default analysis window size.
func BenchmarkSpectrumWindows(b *testing.B) {
	const size = 4096
	for _, tc := range []struct {
		name   string
		window dsp.Window
	}{
		{
			"Hann",
			dsp.Hann,
		},
		{
			"Hamming",
			dsp.Hamming,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			fft, err := dsp.NewFFT(size, tc.window)
			if err != nil {
				b.Fatal(err)
			}
			src := tonePCM(size)
			left, right := make([]float32, size/2+1), make([]float32, size/2+1)
			b.ReportAllocs()
			for b.Loop() {
				fft.Spectrum(left, right, src)
			}
		})
	}
}

func BenchmarkDecimate48000To44100(b *testing.B) {
	for _, size := range []int{256, 2048, 48000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			d, err := dsp.NewDecimator(dsp.DecimationProfile{
				InputHz:    48000,
				OutputHz:   44100,
				PassbandHz: 20000,
			})
			if err != nil {
				b.Fatal(err)
			}
			src, dst := tonePCM(size), make([]dsp.Stereo, size)
			b.ReportAllocs()
			b.SetBytes(int64(size) * 8)
			for b.Loop() {
				d.Process(dst, src)
			}
		})
	}
}

func BenchmarkRMSPower(b *testing.B) {
	for _, size := range []int{256, 2048, 6000, 8192} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			src := tonePCM(size)
			b.ReportAllocs()
			b.SetBytes(int64(size) * 8)
			for b.Loop() {
				dsp.RMSPower(src)
			}
		})
	}
}
