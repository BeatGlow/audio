package xm

import "math"

type replayOptions struct {
	FastTrackerWAV  bool
	AdditionalPlays int
}

// Option adjusts how [NewReplay] builds an XM replay.
type Option func(*replayOptions)

// WithFastTrackerWAV uses the reference WAV renderer's truncated tick lengths
// and fixed-point pitch at the output rate, up to 48 kHz.
func WithFastTrackerWAV() Option {
	return func(o *replayOptions) { o.FastTrackerWAV = true }
}

// WithAdditionalPlays sets the number of extra passes from the native restart
// order, preserving playback state. NewReplay fails if n is negative.
func WithAdditionalPlays(n int) Option {
	return func(o *replayOptions) { o.AdditionalPlays = n }
}

func (r *Replay[T]) advanceWAVClock(outputRate int) float64 {
	const scale = uint64(1 << 56)
	referenceRate := float64(min(outputRate, 48000))
	count := max(1, math.Floor(referenceRate*2.5/float64(r.tempo)))
	// FastTracker's WAV path truncates the integer tick size and carries
	// a 56-bit fraction, including the rounding in its reciprocal multiply.
	whole, fraction := math.Modf(float64(outputRate) * (1 / (referenceRate / count)))
	r.wavClockFraction += uint64(fraction * float64(scale))
	if r.wavClockFraction >= scale {
		r.wavClockFraction -= scale
		whole++
	}
	return whole / float64(outputRate)
}

func fastTrackerSourceRate(period, rate int, linear bool) float64 {
	const fractional = 65536
	referenceRate := float64(min(rate, 48000))
	if !linear {
		coefficient := uint64(math.Round(fractional * 1712 * sampleRate / referenceRate))
		return float64(coefficient/uint64(period)) * referenceRate / fractional
	}
	inverse := int(uint16(9216 - period))
	octave, fraction := inverse/768, inverse%768
	factor := uint64(math.Round(256 * fractional * sampleRate / referenceRate))
	exponential := uint64(math.Round((1 << 24) * math.Exp2(float64(fraction)/768)))
	delta := ((exponential * factor) >> 24) >> ((14 - octave) & 31)
	return float64(delta) * referenceRate / fractional
}
