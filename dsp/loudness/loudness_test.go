package loudness_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
)

type pcmSource[T audio.Sample] struct {
	format audio.Format
	planes audio.Buffer[T]
	offset int
	chunk  int
}

func (s *pcmSource[T]) PCMFormat() audio.Format { return s.format }

func (s *pcmSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	end := min(s.offset+dst.Frames(), s.offset+s.chunk, s.planes.Frames())
	for ch := range dst {
		copy(dst[ch], s.planes[ch][s.offset:end])
	}
	n := end - s.offset
	s.offset = end
	if end == s.planes.Frames() {
		return n, io.EOF
	}
	return n, nil
}

func floatFormat(rate, bits int, layout audio.Layout) audio.Format {
	return audio.Format{
		RateHz:   rate,
		Layout:   layout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: bits},
	}
}

func sine(rate, frames int, frequency, peak, phase float64) []float32 {
	samples := make([]float32, frames)
	for i := range samples {
		samples[i] = float32(peak * math.Sin(2*math.Pi*frequency*float64(i)/float64(rate)+phase))
	}
	return samples
}

func TestMeasureToneWithQuietPassageAndPartialEOF(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			const amplitude = 0.25
			tone := sine(rate, rate, 997, amplitude, 0)
			quiet := sine(rate, 3*rate+137, 997, amplitude/100, 0)
			want := 20*math.Log10(amplitude) - 3.01 + 10*math.Log10(0.85)
			format := floatFormat(rate, 32, audio.MonoLayout)
			for _, chunk := range []int{577, 1024} {
				src := &pcmSource[float32]{
					format: format,
					planes: audio.Buffer[float32]{append(tone, quiet...)},
					chunk:  chunk,
				}
				got, err := loudness.Measure(t.Context(), src)
				// Seven full windows and three boundary windows pass the relative gate.
				if err != nil || !got.HasIntegrated || math.Abs(got.IntegratedLUFS-want) > 0.08 ||
					math.Abs(got.TruePeakDBTP-20*math.Log10(amplitude)) > 0.16 {
					t.Fatalf(
						"Measure = %+v, %v; want approximately %.2f LUFS and %.2f dBTP",
						got,
						err,
						want,
						20*math.Log10(amplitude),
					)
				}
			}
		})
	}
}

func TestMeasureHintsToResampleHighRatePCM(t *testing.T) {
	const rate = 768000
	src := &pcmSource[float32]{
		format: floatFormat(rate, 32, audio.MonoLayout),
		planes: audio.Buffer[float32]{sine(rate, rate/2, 997, 0.25, 0)},
		chunk:  1024,
	}
	if _, err := loudness.Measure(t.Context(), src); !errors.Is(err, audio.ErrFormat) ||
		!strings.Contains(err.Error(), "384000 Hz") ||
		!strings.Contains(err.Error(), "audio.ResampleSource") {
		t.Fatalf("Measure error = %v; want the rate limit and a resampling hint", err)
	}
	resampled, err := audio.ResampleSource[float32](src, 96000)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loudness.Measure(t.Context(), resampled)
	if err != nil || !got.HasIntegrated || math.Abs(got.IntegratedLUFS+15.05) > 0.1 {
		t.Fatalf("Measure after resampling = %+v, %v; want approximately -15.05 LUFS", got, err)
	}
}

func TestMeasureFindsIntersamplePeakAndExcludesLFEFromLoudness(t *testing.T) {
	const rate = 48000
	const amplitude = 0.9
	src := &pcmSource[float32]{
		format: floatFormat(rate, 32, audio.StereoSubwooferLayout),
		planes: audio.Buffer[float32]{
			make([]float32, rate), make([]float32, rate),
			sine(rate, rate, 12000, amplitude, math.Pi/4),
		},
		chunk: 960,
	}
	got, err := loudness.Measure(t.Context(), src)
	if err != nil || got.HasIntegrated || !math.IsInf(got.IntegratedLUFS, -1) ||
		math.Abs(got.TruePeakDBTP-20*math.Log10(amplitude)) > 0.25 {
		t.Fatalf("Measure = %+v, %v; want LFE peak near -0.9 dBTP and no integrated loudness", got, err)
	}

	src.offset = 0
	src.planes = audio.Buffer[float32]{{0}, {0}, {0}}
	got, err = loudness.Measure(t.Context(), src)
	if err != nil || got.HasIntegrated || !math.IsInf(got.TruePeakDBTP, -1) {
		t.Fatalf("silent short clip = %+v, %v", got, err)
	}
}

func TestMeasurePreservesTruePeakAcrossReadsAndEOF(t *testing.T) {
	samples := make([]float32, 1025)
	samples[1023], samples[1024] = 1, 1
	// Annex 2 phase 1 or 2 reaches the sum of its center taps after EOF.
	want := 20 * math.Log10(0.465087890625+0.77978515625)
	for _, chunk := range []int{1, 960, 1024} {
		t.Run(fmt.Sprint(chunk), func(t *testing.T) {
			src := &pcmSource[float32]{
				format: floatFormat(48000, 32, audio.MonoLayout),
				planes: audio.Buffer[float32]{samples},
				chunk:  chunk,
			}
			got, err := loudness.Measure(t.Context(), src)
			if err != nil || !(math.Abs(got.TruePeakDBTP-want) <= 1e-12) || got.HasIntegrated {
				t.Fatalf("Measure = %+v, %v; want %.12f dBTP for a short clip", got, err, want)
			}
		})
	}
}

func TestNormalizationCapsGainAndScalesOnlyReturnedFrames(t *testing.T) {
	ref := loudness.Measurement{
		IntegratedLUFS: -22,
		TruePeakDBTP:   -7,
		HasIntegrated:  true,
	}
	target := loudness.Target{LUFS: -12, PeakCeilingDBTP: -1}
	format := floatFormat(48000, 32, audio.StereoLayout)
	for _, frames := range []int{1, 15, 16, 17, 576, 960, 1024, 1152, 4097} {
		t.Run(fmt.Sprint(frames), func(t *testing.T) {
			left := sine(48000, frames, 997, 0.25, 0.3)
			right := sine(48000, frames, 440, 0.1, 1)
			src := &pcmSource[float32]{
				format: format,
				planes: audio.Buffer[float32]{left, right},
				chunk:  frames,
			}
			scaled, err := loudness.Normalize(src, ref, target)
			if err != nil {
				t.Fatal(err)
			}
			buffered := audio.Buffer[float32]{
				append(append([]float32{}, left...), 7),
				append([]float32{}, right...),
			}
			if err := loudness.NormalizeBuffer(buffered, format, ref, target); err != nil {
				t.Fatal(err)
			}
			dst := audio.Buffer[float32]{make([]float32, frames+1), make([]float32, frames+1)}
			dst[0][frames] = 7
			if n, err := scaled.ReadFrames(dst); n != frames || !errors.Is(err, io.EOF) {
				t.Fatalf("ReadFrames = %d, %v; want %d, EOF", n, err, frames)
			}
			for ch, input := range src.planes {
				for i, sample := range input {
					want := sample * float32(math.Pow(10, 6.0/20))
					if buffered[ch][i] != want || dst[ch][i] != want {
						t.Fatalf(
							"channel %d frame %d: buffer %g, source %g, want %g",
							ch,
							i,
							buffered[ch][i],
							dst[ch][i],
							want,
						)
					}
				}
			}
			if buffered[0][frames] != 7 || dst[0][frames] != 7 {
				t.Fatal("normalization modified a sample beyond the complete frames")
			}
		})
	}
}

func TestNormalizeBufferHandlesPCMTypes(t *testing.T) {
	ref := loudness.Measurement{
		IntegratedLUFS: -20,
		TruePeakDBTP:   -20,
		HasIntegrated:  true,
	}
	target := loudness.Target{LUFS: -20 + 20*math.Log10(2), PeakCeilingDBTP: -1}
	t.Run("float64", func(t *testing.T) {
		// Start one sample in to exercise unaligned vector loads and a scalar tail.
		storage := make([]float64, 66)
		samples := storage[1:]
		for i := range samples {
			samples[i] = float64(i-31) / 128
		}
		if err := loudness.NormalizeBuffer(
			audio.Buffer[float64]{samples},
			floatFormat(48000, 64, audio.MonoLayout),
			ref,
			target,
		); err != nil {
			t.Fatal(err)
		}
		for i, sample := range samples {
			if want := float64(i-31) / 64; math.Abs(sample-want) > 1e-15 {
				t.Fatalf("sample %d = %g, want %g", i, sample, want)
			}
		}
	})
	t.Run("signed valid bits", func(t *testing.T) {
		format := audio.Format{
			RateHz:   48000,
			Layout:   audio.MonoLayout,
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
		}
		pattern := []int32{-5000000, -2, 0, 2, 5000000}
		wantPattern := []int32{-8388608, -4, 0, 4, 8388607}
		buf := audio.Buffer[int32]{make([]int32, 97)}
		want := make([]int32, len(buf[0]))
		for i := range buf[0] {
			buf[0][i], want[i] = pattern[i%len(pattern)], wantPattern[i%len(pattern)]
		}
		if err := loudness.NormalizeBuffer(buf, format, ref, target); err != nil ||
			!reflect.DeepEqual(buf[0], want) {
			t.Fatalf("signed samples = %v, %v; want %v", buf[0], err, want)
		}
	})
	t.Run("unsigned midpoint", func(t *testing.T) {
		format := audio.Format{
			RateHz:   48000,
			Layout:   audio.MonoLayout,
			Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8},
		}
		buf := audio.Buffer[uint8]{{1, 127, 128, 129, 255}}
		want := []uint8{0, 126, 128, 130, 255}
		if err := loudness.NormalizeBuffer(buf, format, ref, target); err != nil ||
			!reflect.DeepEqual(buf[0], want) {
			t.Fatalf("unsigned samples = %v, %v; want %v", buf[0], err, want)
		}
	})
}

func TestMeasurePropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	src := &pcmSource[float32]{format: floatFormat(48000, 32, audio.MonoLayout)}
	if _, err := loudness.Measure(ctx, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("Measure error = %v; want context.Canceled", err)
	}
}

func TestNormalizeBufferRoundsSignedHalfSamples(t *testing.T) {
	format := audio.Format{
		RateHz:   48000,
		Layout:   audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 32},
	}
	ref := loudness.Measurement{
		IntegratedLUFS: 0,
		TruePeakDBTP:   -3,
		HasIntegrated:  true,
	}
	input := []int32{math.MinInt32, -11, -3, -1, 0, 1, 3, 11, math.MaxInt32}
	for _, factor := range []float64{0.5, math.Nextafter(0.5, 0), 0.49999999999999, 1.5} {
		t.Run(fmt.Sprint(factor), func(t *testing.T) {
			target := loudness.Target{LUFS: 20 * math.Log10(factor), PeakCeilingDBTP: 0}
			// The last case is peak-capped. Use the same effective dB
			// target to establish each expected PCM value.
			gain := math.Pow(10, min(target.LUFS, 3)/20)
			samples := make([]int32, 97)
			for i := range samples {
				samples[i] = input[i%len(input)]
			}
			if err := loudness.NormalizeBuffer(
				audio.Buffer[int32]{samples},
				format,
				ref,
				target,
			); err != nil {
				t.Fatal(err)
			}
			for i, got := range samples {
				value := math.Round(float64(input[i%len(input)]) * gain)
				want := int32(min(max(value, math.MinInt32), math.MaxInt32))
				if got != want {
					t.Fatalf("sample %d = %d; want %d", i, got, want)
				}
			}
		})
	}
}

func TestNormalizeBufferSigned16BitPCM(t *testing.T) {
	for _, bits := range []int{12, 16} {
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			format := audio.Format{
				RateHz:   48000,
				Layout:   audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
			}
			limit := 1 << (bits - 1)
			input := []int16{int16(-limit), int16(-limit / 2), -11, -3, -1, 0, 1, 3, 11,
				int16(limit / 2), int16(limit - 1)}
			lower, upper := -float64(limit), float64(limit-1)
			ref := loudness.Measurement{
				IntegratedLUFS: 0,
				TruePeakDBTP:   -6,
				HasIntegrated:  true,
			}
			for _, factor := range []float64{
				0.5,
				math.Nextafter(0.5, 0),
				0.49999999999999,
				0.83,
				1.5,
				1e305,
			} {
				target := loudness.Target{LUFS: 20 * math.Log10(factor), PeakCeilingDBTP: 0}
				ref.TruePeakDBTP = min(-6, -target.LUFS)
				gain := math.Pow(10, target.LUFS/20)
				storage := make([]int16, 99)
				storage[0], storage[98] = 123, 123
				samples := storage[1:98]
				for i := range samples {
					samples[i] = input[i%len(input)]
				}
				if err := loudness.NormalizeBuffer(
					audio.Buffer[int16]{samples},
					format,
					ref,
					target,
				); err != nil {
					t.Fatal(err)
				}
				for i, got := range samples {
					value := math.Round(float64(input[i%len(input)]) * gain)
					want := int16(min(max(value, lower), upper))
					if got != want {
						t.Fatalf("gain %.16g frame %d: got %d, want %d", gain, i, got, want)
					}
				}
				if storage[0] != 123 || storage[98] != 123 {
					t.Fatal("normalization modified samples outside the PCM buffer")
				}
			}
		})
	}
}
