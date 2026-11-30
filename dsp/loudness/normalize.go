package loudness

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/BeatGlow/audio"
)

// Target sets the desired loudness and the maximum permitted true peak.
type Target struct {
	LUFS            float64
	PeakCeilingDBTP float64
}

// Normalize wraps src and applies one fixed gain as frames are read. The
// caller owns src and should measure it separately before playback. Use the
// returned source for reads. Context-aware reads and seeking are preserved
// when the source supports them. If integrated loudness is unavailable, only
// attenuation to meet the peak ceiling is allowed.
func Normalize[T audio.Sample](
	src audio.Source[T],
	reference Measurement,
	target Target,
) (audio.Source[T], error) {
	if src == nil {
		return nil, errors.New("loudness: normalization requires a source")
	}
	format := src.PCMFormat()
	gain, err := newGain[T](format, reference, target)
	if err != nil {
		return nil, err
	}
	if gain.factor == 1 {
		return src, nil
	}
	scaled := &normalizedSource[T]{
		src:      src,
		channels: len(format.Layout),
		gain:     gain,
	}
	seeker, seeks := src.(audio.FrameSeeker)
	if contextual, ok := src.(audio.ContextSource[T]); ok {
		wrapped := &normalizedContextSource[T]{
			normalizedSource: scaled,
			src:              contextual,
		}
		if seeks {
			return struct {
				audio.ContextSource[T]
				audio.FrameSeeker
			}{
				wrapped,
				seeker,
			}, nil
		}
		return wrapped, nil
	}
	if seeks {
		return struct {
			audio.Source[T]
			audio.FrameSeeker
		}{
			scaled,
			seeker,
		}, nil
	}
	return scaled, nil
}

// NormalizeBuffer applies fixed gain to the complete frames of buf in place.
// Planes must be writable and disjoint. Pass the same reference and target for
// every chunk of a stream. The reference peak must cover the input being scaled.
// Integer PCM rounds to nearest with ties away from zero and saturates to its
// valid-bit range. Floating-point PCM is scaled without clipping.
func NormalizeBuffer[T audio.Sample](
	buf audio.Buffer[T],
	format audio.Format,
	reference Measurement,
	target Target,
) error {
	gain, err := newGain[T](format, reference, target)
	if err != nil {
		return err
	}
	if buf.Channels() != len(format.Layout) {
		return fmt.Errorf("%w: loudness buffer has wrong channel count", audio.ErrFormat)
	}
	applyGain(gain, buf, buf.Frames())
	return nil
}

type normalizedSource[T audio.Sample] struct {
	src      audio.Source[T]
	channels int
	gain     pcmGain
}

func (s *normalizedSource[T]) PCMFormat() audio.Format {
	return s.src.PCMFormat()
}

func (s *normalizedSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return s.read(dst, s.src.ReadFrames)
}

func (s *normalizedSource[T]) read(
	dst audio.Buffer[T],
	read func(audio.Buffer[T]) (int, error),
) (int, error) {
	if dst.Channels() != s.channels {
		return 0, fmt.Errorf("%w: loudness buffer has wrong channel count", audio.ErrFormat)
	}
	n, err := read(dst)
	if n < 0 || n > dst.Frames() {
		return 0, errors.New("loudness: invalid PCM source frame count")
	}
	applyGain(s.gain, dst, n)
	return n, err
}

type normalizedContextSource[T audio.Sample] struct {
	*normalizedSource[T]
	src audio.ContextSource[T]
}

func (s *normalizedContextSource[T]) ReadFramesContext(
	ctx context.Context,
	dst audio.Buffer[T],
) (int, error) {
	if ctx == nil {
		return 0, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return s.read(dst, func(buf audio.Buffer[T]) (int, error) {
		return s.src.ReadFramesContext(ctx, buf)
	})
}

type pcmGain struct {
	kind                      reflect.Kind
	factor, center, fullScale float64
}

func newGain[T audio.Sample](
	format audio.Format,
	reference Measurement,
	target Target,
) (pcmGain, error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return pcmGain{}, err
	}
	if !finite(target.LUFS) || !finite(target.PeakCeilingDBTP) || target.PeakCeilingDBTP > 0 {
		return pcmGain{}, errors.New(
			"loudness: target must be finite with a true-peak ceiling at or below 0 dBTP",
		)
	}
	if math.IsNaN(reference.TruePeakDBTP) || math.IsInf(reference.TruePeakDBTP, 1) ||
		(reference.HasIntegrated &&
			(!finite(reference.IntegratedLUFS) || !finite(reference.TruePeakDBTP))) {
		return pcmGain{}, errors.New("loudness: invalid normalization reference")
	}

	// An unmeasurable track can still be attenuated to its peak ceiling.
	requested := 0.0
	if reference.HasIntegrated {
		requested = target.LUFS - reference.IntegratedLUFS
	}
	gainDB := min(requested, target.PeakCeilingDBTP-reference.TruePeakDBTP)
	factor := gainFactor(gainDB)
	if !finite(factor) {
		return pcmGain{}, errors.New("loudness: playback gain is out of range")
	}
	center, fullScale := pcmLevels(format.Encoding)
	return pcmGain{
		kind:      reflect.TypeFor[T]().Kind(),
		factor:    factor,
		center:    center,
		fullScale: fullScale,
	}, nil
}

// Compute the logarithm once using the platform's math implementation.
var logTen = math.Log(10)

func gainFactor(decibels float64) float64 {
	exponent := decibels / 20
	if exponent == 0 {
		return 1
	}
	// Within 10 dB, Pow has only a fractional term. Keep its reciprocal
	// for attenuation to preserve rounding at integer PCM half samples.
	if magnitude := math.Abs(exponent); magnitude < 0.5 {
		factor := math.Exp(magnitude * logTen)
		if exponent < 0 {
			return 1 / factor
		}
		return factor
	}
	return math.Pow(10, exponent)
}

func applyGain[T audio.Sample](g pcmGain, buf audio.Buffer[T], frames int) {
	if g.factor == 1 || frames == 0 {
		return
	}
	switch g.kind {
	case reflect.Float32:
		factor := float32(g.factor)
		wideGain := math.IsInf(float64(factor), 0) || factor == 0 && g.factor != 0
		for _, plane := range buf {
			samples := plane[:frames]
			if wideGain {
				for i, sample := range samples {
					samples[i] = T(float64(sample) * g.factor)
				}
			} else if typed, ok := any(samples).([]float32); ok {
				scale32(typed, factor)
			} else {
				for i, sample := range samples {
					samples[i] = T(float32(sample) * factor)
				}
			}
		}
	case reflect.Float64:
		for _, plane := range buf {
			samples := plane[:frames]
			if typed, ok := any(samples).([]float64); ok {
				scale64(typed, g.factor)
			} else {
				for i, sample := range samples {
					samples[i] = T(float64(sample) * g.factor)
				}
			}
		}
	default:
		lower, upper := -g.fullScale, g.fullScale-1
		for _, plane := range buf {
			samples := plane[:frames]
			switch typed := any(samples).(type) {
			case []int16:
				scaleInt16(typed, g.factor, lower, upper)
			case []int32:
				scaleInt32(typed, g.factor, lower, upper)
			default:
				for i, sample := range samples {
					scaled := math.Round((float64(sample) - g.center) * g.factor)
					samples[i] = T(min(max(scaled, lower), upper) + g.center)
				}
			}
		}
	}
}
