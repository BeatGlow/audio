package opl

import "github.com/BeatGlow/audio/internal/st3sinc"

// Output resamples the native output of a [Chip] with the st3sinc
// interpolation kernel. The phase remains continuous across register writes
// and reads.
type Output struct {
	resampler st3sinc.Resampler
	chip      *Chip
}

// NewOutput sets up output of a chip of the given variant at the requested
// positive sample rate in Hz.
func NewOutput(variant Variant, rateHz int) *Output {
	return &Output{
		chip:      New(variant),
		resampler: st3sinc.New(RateHz, rateHz),
	}
}

// Write writes value to the chip register at address; see [Chip.Write].
func (o *Output) Write(address uint16, value uint8) { o.chip.Write(address, value) }

// SetPan sets the output gains of a chip channel; see [Chip.SetPan].
func (o *Output) SetPan(channel int, left, right float32) { o.chip.SetPan(channel, left, right) }

// Status returns the status register bits that are not timer flags; see
// [Chip.Status].
func (o *Output) Status() Status { return o.chip.Status() }

// RenderFrame produces one output frame, left then right.
func (o *Output) RenderFrame() (left, right float32) {
	f := o.resampler.Sample(func() st3sinc.Frame {
		l, r := o.chip.Sample()
		return st3sinc.Frame{l, r}
	})
	return f[0], f[1]
}
