// Package st3sinc resamples the hardware mixers used by Scream Tracker 3.
package st3sinc

import "math"

// Frame holds one stereo sample pair.
type Frame [2]float32

// Resampler bridges a hardware sample clock to the requested output rate.
// The Kaiser-windowed kernel is adapted from st3play. See LICENSE.st3play.
type Resampler struct {
	step, phase uint64
	history     [16]Frame
}

// New prepares a resampler for positive input and output rates.
func New(inputRate float64, outputRate int) Resampler {
	return Resampler{step: uint64(math.Round((inputRate / float64(outputRate)) * (1 << 32)))}
}

// Sample advances the hardware clock and returns one filtered output frame.
func (r *Resampler) Sample(next func() Frame) Frame {
	r.phase += r.step
	for r.phase >= 1<<32 {
		r.phase -= 1 << 32
		copy(r.history[:], r.history[1:])
		r.history[len(r.history)-1] = next()
	}
	index := r.phase >> 24
	fraction := float32(r.phase&0xffffff) / (1 << 24)
	var value Frame
	for tap, sample := range r.history {
		first, second := sincTable[index][tap], sincTable[index+1][tap]
		scale := first + (second-first)*fraction
		value[0] += sample[0] * scale
		value[1] += sample[1] * scale
	}
	return value
}
