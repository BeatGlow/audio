package opl2

import "github.com/BeatGlow/audio/internal/st3sinc"

// Output resamples the chip's native output with the st3play interpolation
// kernel. The phase remains continuous across register writes and reads.
type Output struct {
	Chip
	resampler st3sinc.Resampler
}

// NewOutput sets up native OPL2 output at the requested positive sample rate.
func NewOutput(rate int) Output {
	return Output{
		Chip:      New(),
		resampler: st3sinc.New(Rate, rate),
	}
}

// RenderSample produces one output frame.
func (o *Output) RenderSample() float32 {
	return o.resampler.Sample(func() st3sinc.Frame {
		value := o.Sample()
		return st3sinc.Frame{value, value}
	})[0]
}
