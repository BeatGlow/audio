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
	gateOffset      = -0.691
	maxSampleRateHz = 384000
)

var absoluteGatePower = math.Pow(10, (-70-gateOffset)/10)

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
		return Measurement{}, fmt.Errorf("%w: loudness sample rate %d Hz exceeds %d Hz (use audio.ResampleSource before measuring)",
			audio.ErrFormat, format.RateHz, maxSampleRateHz)
	}
	if format.RateHz < 8000 {
		return Measurement{}, fmt.Errorf("%w: unsupported loudness sample rate %d",
			audio.ErrFormat, format.RateHz)
	}
	channels, err := measurementChannels(format)
	if err != nil {
		return Measurement{}, err
	}
	center, fullScale := pcmLevels(format.Encoding)
	inverseFullScale := 1 / fullScale
	const readFrames = 1024
	buf := audio.BufferPlanes(make([][]T, len(channels)), make([]T, len(channels)*readFrames), readFrames, readFrames)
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
		for frame := range n {
			var power float64
			for ch, plane := range buf {
				sample := (float64(plane[frame]) - center) * inverseFullScale
				if !finite(sample) {
					return Measurement{}, errors.New("loudness: nonfinite PCM sample")
				}
				power += channels[ch].add(sample)
			}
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
		peak = max(peak, channels[ch].peak.finish())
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
	weight          float64
	shelf, highpass biquad
	peak            truePeak
}

func (ch *measurementChannel) add(sample float64) float64 {
	ch.peak.add(sample)
	if ch.weight == 0 {
		return 0
	}
	weighted := ch.highpass.apply(ch.shelf.apply(sample))
	return ch.weight * weighted * weighted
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
		case audio.Mono, audio.FrontLeft, audio.FrontRight, audio.FrontCenter,
			audio.FrontLeftOfCenter, audio.FrontRightOfCenter, audio.BackCenter,
			audio.TopCenter, audio.TopFrontLeft, audio.TopFrontCenter, audio.TopFrontRight,
			audio.TopBackLeft, audio.TopBackCenter, audio.TopBackRight,
			audio.TopSideLeft, audio.TopSideRight,
			audio.BottomFrontLeft, audio.BottomFrontCenter, audio.BottomFrontRight:
			weight = 1
			main++
		case audio.SideLeft, audio.SideRight, audio.WideFrontLeft, audio.WideFrontRight:
			weight = 1.41
			main++
		case audio.BackLeft, audio.BackRight:
			weight = 1
			if !hasSide {
				weight = 1.41
			}
			main++
		case audio.Subwoofer, audio.SecondSubwoofer:
		default:
			return nil, fmt.Errorf("%w: unsupported loudness channel %q", audio.ErrFormat, label)
		}
		channels[i] = measurementChannel{weight: weight, shelf: shelf, highpass: highpass}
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

func (b *biquad) apply(sample float64) float64 {
	value := b.b0*sample + b.z1
	b.z1 = b.b1*sample - b.a1*value + b.z2
	b.z2 = b.b2*sample - b.a2*value
	return value
}

// Bilinear transform parameters reproduce the Annex 1 coefficients at 48 kHz.
func kWeighting(rate int) (shelf, highpass biquad) {
	k := math.Tan(math.Pi * 1681.974450955533 / float64(rate))
	const shelfQ = 0.7071752369554196
	hi := math.Pow(10, 3.999843853973347/20)
	mid := math.Pow(hi, 0.4996667741545416)
	d := 1 + k/shelfQ + k*k
	shelf = biquad{
		b0: (hi + mid*k/shelfQ + k*k) / d,
		b1: 2 * (k*k - hi) / d,
		b2: (hi - mid*k/shelfQ + k*k) / d,
		a1: 2 * (k*k - 1) / d,
		a2: (1 - k/shelfQ + k*k) / d,
	}

	k = math.Tan(math.Pi * 38.13547087602444 / float64(rate))
	const highpassQ = 0.5003270373238773
	d = 1 + k/highpassQ + k*k
	highpass = biquad{
		b0: 1, b1: -2, b2: 1,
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
	return !math.IsInf(value, 0) && !math.IsNaN(value)
}
