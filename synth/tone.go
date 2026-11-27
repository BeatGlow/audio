// Package synth generates typed PCM sources.
package synth

import (
	"errors"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Tone generates an indefinite mono sine wave.
type Tone[T audio.Sample] struct {
	format audio.PCMFormat
	phase  uint64
	step   uint64
	gain   float64
	half   float64
	offset float64
}

// NewTone creates a mono source at hz and linear gain in [0, 1].
func NewTone[T audio.Sample](format audio.PCMFormat, hz, gain float64) (*Tone[T], error) {
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	if len(format.Layout) != 1 || !(hz > 0 && hz < float64(format.RateHz)/2) || !(gain >= 0 && gain <= 1) {
		return nil, errors.New("invalid mono tone configuration")
	}
	step := uint64(math.Round(math.Ldexp(hz/float64(format.RateHz), 64)))
	if step == 0 {
		return nil, errors.New("tone frequency is below phase resolution")
	}
	t := &Tone[T]{format: format.Clone(), step: step, gain: gain}
	if format.Encoding.Kind != audio.FloatPCM {
		t.half = math.Ldexp(1, format.Encoding.Bits-1)
		if format.Encoding.Kind == audio.UnsignedPCM {
			t.offset = t.half
		}
	}
	return t, nil
}

// PCMFormat reports the configured tone format.
func (t *Tone[T]) PCMFormat() audio.PCMFormat { return t.format.Clone() }

// ReadFrames fills the caller's mono plane, maintaining phase across reads.
func (t *Tone[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if len(dst) != 1 {
		return 0, errors.New("tone requires one destination channel")
	}
	const phaseToRadians = (2 * math.Pi) / (1 << 64)
	if t.format.Encoding.Kind == audio.FloatPCM {
		for i := range dst[0] {
			dst[0][i] = T(t.gain * math.Sin(float64(t.phase)*phaseToRadians))
			t.phase += t.step
		}
	} else {
		for i := range dst[0] {
			value := math.Round(t.half * t.gain * math.Sin(float64(t.phase)*phaseToRadians))
			dst[0][i] = T(max(-t.half, min(t.half-1, value)) + t.offset)
			t.phase += t.step
		}
	}
	return len(dst[0]), nil
}

// SeekTime sets the same phase the oscillator would have reached by rendering
// from time zero to the corresponding frame.
func (t *Tone[T]) SeekTime(at time.Duration) (time.Duration, error) {
	frame, ok := pcmformat.FrameAt(at, t.format.RateHz)
	if !ok {
		return 0, errors.New("invalid tone seek time")
	}
	actual, ok := pcmformat.TimeAtFrame(frame, t.format.RateHz)
	if !ok {
		return 0, errors.New("tone seek time overflow")
	}
	t.phase = uint64(frame) * t.step
	return actual, nil
}
