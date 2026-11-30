package loudness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
)

// Measurement contains integrated loudness and maximum true peak.
type Measurement struct {
	IntegratedLUFS float64 // Negative infinity when no complete block passes the gate.
	TruePeakDBTP   float64 // Negative infinity for digital silence or empty input.
	HasIntegrated  bool    // Whether at least one complete block passes both gates.
}

const (
	maxSampleRateHz   = 384000
	gateOffset        = -0.691                // ITU-R BS.1770-5 Annex 1, equation (2).
	absoluteGatePower = 1.1724653045822981e-7 // Annex 1 absolute gate: 10^((-70 - gateOffset) / 10).
	surroundWeight    = 1.41                  // Annex 1 Table 3 and Annex 3 Table 4.
)

// Measure reads src from its current position through EOF. The caller owns src.
// It accepts sample rates from 8000 to 384000 Hz. Use [audio.ResampleSource]
// to downsample higher-rate PCM before measuring. The result describes the
// resampled signal. Cancellation interrupts a blocked read when src implements
// [audio.ContextSource].
func Measure[T audio.Sample](ctx context.Context, src audio.Source[T]) (Measurement, error) {
	if ctx == nil {
		return Measurement{}, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return Measurement{}, err
	}
	if src == nil {
		return Measurement{}, errors.New("loudness: measurement requires a source")
	}
	format := src.PCMFormat()
	if err := audio.ValidateFormat[T](format); err != nil {
		return Measurement{}, err
	}
	if format.RateHz > maxSampleRateHz {
		return Measurement{}, fmt.Errorf(
			"%w: loudness sample rate %d Hz exceeds %d Hz (use audio.ResampleSource before measuring)",
			audio.ErrFormat,
			format.RateHz,
			maxSampleRateHz,
		)
	}
	if format.RateHz < 8000 {
		return Measurement{}, fmt.Errorf(
			"%w: unsupported loudness sample rate %d",
			audio.ErrFormat,
			format.RateHz,
		)
	}
	channels, err := measurementChannels(format)
	if err != nil {
		return Measurement{}, err
	}
	peakCoefficients := referencePeakCoefficients()
	center, fullScale := pcmLevels(format.Encoding)
	inverseFullScale := 1 / fullScale
	const readFrames = 1024
	buf := audio.BufferPlanes(
		make([][]T, len(channels)),
		make([]T, len(channels)*readFrames),
		readFrames,
		readFrames,
	)
	var samples [readFrames + peakTaps - 1]float64
	var powers [readFrames]float64
	window := make([]float64, (2*format.RateHz+2)/5)
	hop := (format.RateHz + 5) / 10
	untilBlock := len(window)
	var blocks []float64
	var write int

	read := src.ReadFrames
	if contextual, ok := src.(audio.ContextSource[T]); ok {
		read = func(dst audio.Buffer[T]) (int, error) {
			return contextual.ReadFramesContext(ctx, dst)
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return Measurement{}, err
		}
		n, err := read(buf)
		if n < 0 || n > readFrames {
			return Measurement{}, errors.New("loudness: invalid PCM source frame count")
		}
		if n == 0 && err == nil {
			return Measurement{}, io.ErrNoProgress
		}
		peakSamples := samples[:peakTaps-1+n]
		pcm := peakSamples[peakTaps-1:]
		clear(powers[:n])
		for i, plane := range buf {
			channel := &channels[i]
			for frame, value := range plane[:n] {
				sample := (float64(value) - center) * inverseFullScale
				if !finite(sample) {
					return Measurement{}, errors.New("loudness: nonfinite PCM sample")
				}
				pcm[frame] = sample
			}
			if channel.weight != 0 {
				channel.addPowers(powers[:n], pcm)
			}
			channel.peak.add(peakSamples, &peakCoefficients)
		}
		for _, power := range powers[:n] {
			window[write] = power
			write++
			if write == len(window) {
				write = 0
			}
			untilBlock--
			if untilBlock == 0 {
				untilBlock = hop
				// Sum the current window directly to avoid drift across long scans.
				var sum float64
				for _, power := range window {
					sum += power
				}
				if !finite(sum) {
					return Measurement{}, errors.New("loudness: PCM block power overflow")
				}
				if mean := sum / float64(len(window)); mean > absoluteGatePower {
					blocks = append(blocks, mean)
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return Measurement{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Measurement{}, err
	}

	var peak float64
	for ch := range channels {
		peak = max(peak, channels[ch].peak.finish(&peakCoefficients))
	}
	if !finite(peak) {
		return Measurement{}, errors.New("loudness: PCM true peak overflow")
	}
	result := Measurement{
		IntegratedLUFS: math.Inf(-1),
		TruePeakDBTP:   20 * math.Log10(peak),
	}
	if ungated := meanAbove(blocks, absoluteGatePower); ungated > 0 {
		if power := meanAbove(blocks, max(absoluteGatePower, ungated/10)); power > 0 {
			result.IntegratedLUFS = gateOffset + 10*math.Log10(power)
			result.HasIntegrated = true
		}
	}
	return result, nil
}

func meanAbove(blocks []float64, gate float64) float64 {
	var mean float64
	var count int
	for _, power := range blocks {
		if power > gate {
			count++
			mean += (power - mean) / float64(count)
		}
	}
	return mean
}

type measurementChannel struct {
	weight   float64
	shelf    biquad
	highpass rlbBiquad
	peak     truePeak
}

func measurementChannels(format audio.Format) ([]measurementChannel, error) {
	channels := make([]measurementChannel, len(format.Layout))
	shelf, highpass := kWeighting(format.RateHz)
	var main int
	// Back-labelled planes represent the Annex 1 surrounds in a 5.1
	// layout. With distinct side planes, the rear pair is outside 120
	// degrees and has unit weight under Annex 3.
	hasSide := slices.Contains(format.Layout, audio.SideLeft) ||
		slices.Contains(format.Layout, audio.SideRight)
	for i, label := range format.Layout {
		var weight float64
		switch label {
		case audio.Mono,
			audio.FrontLeft,
			audio.FrontRight,
			audio.FrontCenter,
			audio.FrontLeftOfCenter,
			audio.FrontRightOfCenter,
			audio.BackCenter,
			audio.TopCenter,
			audio.TopFrontLeft,
			audio.TopFrontCenter,
			audio.TopFrontRight,
			audio.TopBackLeft,
			audio.TopBackCenter,
			audio.TopBackRight,
			audio.TopSideLeft,
			audio.TopSideRight,
			audio.BottomFrontLeft,
			audio.BottomFrontCenter,
			audio.BottomFrontRight:
			weight = 1
			main++
		case audio.SideLeft,
			audio.SideRight,
			audio.WideFrontLeft,
			audio.WideFrontRight:
			weight = surroundWeight
			main++
		case audio.BackLeft,
			audio.BackRight:
			weight = 1
			if !hasSide {
				weight = surroundWeight
			}
			main++
		case audio.Subwoofer,
			audio.SecondSubwoofer:
		default:
			return nil, fmt.Errorf("%w: unsupported loudness channel %q", audio.ErrFormat, label)
		}
		channels[i] = measurementChannel{
			weight:   weight,
			shelf:    shelf,
			highpass: highpass,
		}
		if label == audio.Mono && len(channels) != 1 {
			return nil, fmt.Errorf("%w: mono channel in a multichannel layout", audio.ErrFormat)
		}
	}
	if main == 0 {
		return nil, fmt.Errorf("%w: unsupported loudness layout %v", audio.ErrFormat, format.Layout)
	}
	return channels, nil
}

type biquad struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

// The RLB numerator is [1, -2, 1] at every sample rate.
type rlbBiquad struct {
	a1, a2 float64
	z1, z2 float64
}

func (ch *measurementChannel) addPowers(powers, samples []float64) {
	const rlbB1 = -2.0 // ITU-R BS.1770-5 Annex 1, Table 2.
	shelf, highpass := ch.shelf, ch.highpass
	s1, s2 := shelf.z1, shelf.z2
	h1, h2 := highpass.z1, highpass.z2
	weight := ch.weight
	// Hold the filter state locally while processing each plane's block.
	for frame, sample := range samples[:len(powers)] {
		shelved := shelf.b0*sample + s1
		s1 = shelf.b1*sample - shelf.a1*shelved + s2
		s2 = shelf.b2*sample - shelf.a2*shelved

		weighted := shelved + h1
		h1 = rlbB1*shelved - highpass.a1*weighted + h2
		h2 = shelved - highpass.a2*weighted
		powers[frame] += weight * weighted * weighted
	}
	ch.shelf.z1, ch.shelf.z2 = s1, s2
	ch.highpass.z1, ch.highpass.z2 = h1, h2
}

func kWeighting(rate int) (shelf biquad, highpass rlbBiquad) {
	if rate == 48000 {
		const (
			// ITU-R BS.1770-5 Annex 1, Table 1 (head filter at 48 kHz).
			shelfB0 = 1.53512485958697
			shelfB1 = -2.69169618940638
			shelfB2 = 1.19839281085285
			shelfA1 = -1.69065929318241
			shelfA2 = 0.73248077421585

			// ITU-R BS.1770-5 Annex 1, Table 2 (RLB filter at 48 kHz).
			highpassA1 = -1.99004745483398
			highpassA2 = 0.99007225036621
		)
		return biquad{
			b0: shelfB0,
			b1: shelfB1,
			b2: shelfB2,
			a1: shelfA1,
			a2: shelfA2,
		}, rlbBiquad{
			a1: highpassA1,
			a2: highpassA2,
		}
	}

	// Other rates use the bilinear-transform parameters in libebur128's
	// ebur128_init_filter to match the Annex 1 response.
	// https://github.com/jiixyj/libebur128/blob/v1.2.6/ebur128/ebur128.c
	const (
		shelfFrequencyHz    = 1681.974450955533
		shelfQ              = 0.7071752369554196
		shelfHighGain       = 1.5848647011308556 // 10^(3.999843853973347 / 20).
		shelfMidGain        = 1.2587209302325617 // shelfHighGain^0.4996667741545416.
		highpassFrequencyHz = 38.13547087602444
		highpassQ           = 0.5003270373238773
	)
	k := math.Tan(math.Pi * shelfFrequencyHz / float64(rate))
	d := 1 + k/shelfQ + k*k
	shelf = biquad{
		b0: (shelfHighGain + shelfMidGain*k/shelfQ + k*k) / d,
		b1: 2 * (k*k - shelfHighGain) / d,
		b2: (shelfHighGain - shelfMidGain*k/shelfQ + k*k) / d,
		a1: 2 * (k*k - 1) / d,
		a2: (1 - k/shelfQ + k*k) / d,
	}

	k = math.Tan(math.Pi * highpassFrequencyHz / float64(rate))
	d = 1 + k/highpassQ + k*k
	highpass = rlbBiquad{
		a1: 2 * (k*k - 1) / d,
		a2: (1 - k/highpassQ + k*k) / d,
	}
	return shelf, highpass
}

func pcmLevels(encoding audio.Encoding) (center, fullScale float64) {
	if encoding.Kind == audio.FloatPCM {
		return 0, 1
	}
	fullScale = math.Ldexp(1, encoding.Bits-1)
	if encoding.Kind == audio.UnsignedPCM {
		center = fullScale
	}
	return center, fullScale
}

func finite(value float64) bool {
	return math.Abs(value) <= math.MaxFloat64
}
