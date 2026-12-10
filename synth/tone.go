package synth

import (
	"fmt"
	"math"
	"time"

	"github.com/BeatGlow/audio"
)

const phaseToRadians = (2 * math.Pi) / (1 << 64)

// Tone generates an indefinite mono sine wave.
type Tone[T audio.Sample] struct {
	format audio.Format
	phase  uint64
	step   uint64
	gain   float64
	half   float64
	offset float64
}

// NewTone creates a mono source at hz and linear gain in [0, 1].
func NewTone[T audio.Sample](format audio.Format, hz, gain float64) (*Tone[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if len(format.Layout) != 1 || !(hz > 0 && hz < float64(format.RateHz)/2) || !(gain >= 0 && gain <= 1) {
		return nil, invalidf("invalid mono tone configuration")
	}
	step := sineStep(hz, format.RateHz)
	if step == 0 {
		return nil, invalidf("tone frequency is below phase resolution")
	}
	half, offset := pcmLevels(format.Encoding)
	return &Tone[T]{
		format: format.Clone(),
		step:   step,
		gain:   gain,
		half:   half,
		offset: offset,
	}, nil
}

// PCMFormat reports the configured tone format.
func (t *Tone[T]) PCMFormat() audio.Format { return t.format.Clone() }

// ReadFrames fills the caller's mono plane, maintaining phase across reads.
func (t *Tone[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if len(dst) != 1 {
		return 0, fmt.Errorf("synth: %w: tone requires one destination channel", audio.ErrFormat)
	}
	if t.format.Encoding.Kind == audio.FloatPCM {
		for i := range dst[0] {
			dst[0][i] = T(t.gain * math.Sin(float64(t.phase)*phaseToRadians))
			t.phase += t.step
		}
	} else {
		for i := range dst[0] {
			value := t.half * t.gain * math.Sin(float64(t.phase)*phaseToRadians)
			dst[0][i] = T(roundIntegerPCM(value, t.half, t.offset))
			t.phase += t.step
		}
	}
	return len(dst[0]), nil
}

// SeekTime sets the same phase the oscillator would have reached by rendering
// from time zero to the corresponding frame.
func (t *Tone[T]) SeekTime(at time.Duration) (time.Duration, error) {
	frame, ok := audio.FrameAt(at, t.format.RateHz)
	if !ok {
		return 0, invalidf("invalid tone seek time")
	}
	actual, ok := audio.TimeAtFrame(frame, t.format.RateHz)
	if !ok {
		return 0, invalidf("tone seek time overflow")
	}
	return actual, t.SeekFrame(frame)
}

// SeekFrame restores the phase at a zero-based output frame.
func (t *Tone[T]) SeekFrame(frame int64) error {
	if frame < 0 {
		return invalidf("invalid tone seek frame")
	}
	t.phase = uint64(frame) * t.step
	return nil
}

func sineStep(hz float64, rate int) uint64 {
	return uint64(math.Round(math.Ldexp(hz/float64(rate), 64)))
}

func pcmLevels(encoding audio.Encoding) (half, offset float64) {
	if encoding.Kind == audio.FloatPCM {
		return 0, 0
	}
	half = math.Ldexp(1, encoding.Bits-1)
	if encoding.Kind == audio.UnsignedPCM {
		offset = half
	}
	return half, offset
}

// roundIntegerPCM rounds a scaled sample to its integer code and saturates
// it. Exact ties round half away from zero, as the audio package's PCM
// conversion does (tag C: one rounding rule for all integer PCM output).
func roundIntegerPCM(value, half, offset float64) float64 {
	return max(-half, min(half-1, math.Round(value))) + offset
}
