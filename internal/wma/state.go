package wma

import (
	"slices"

	"github.com/BeatGlow/audio"
)

// PacketDecoder decodes WMA blocks and can save independent playback state
// between blocks. Clones share only immutable stream configuration.
type PacketDecoder[T audio.Sample] interface {
	PCMFormat() audio.Format
	Decode([]byte, func(audio.Buffer[T]) error) error
	Drain(func(audio.Buffer[T]) error) error
	Clone() PacketDecoder[T]
}

func (d *Decoder) Clone() PacketDecoder[float32] {
	next := *d
	next.carry.data = slices.Clone(d.carry.data)
	next.channels = slices.Clone(d.channels)
	for i, ch := range d.channels {
		out := &next.channels[i]
		out.exponents = slices.Clone(ch.exponents)
		out.overlap = slices.Clone(ch.overlap)
		out.codes = make([]int, len(ch.codes))
		out.spectrum = make([]float64, len(ch.spectrum))
		out.noisy = make([]bool, len(ch.noisy))
		out.gains = make([]int, len(ch.gains))
	}
	next.pcm = make(audio.Buffer[float32], len(d.pcm))
	next.phase = make([]complex128, len(d.phase))
	return &next
}

func (d *Pro) Clone() PacketDecoder[float32] {
	next := *d
	next.carry.data = slices.Clone(d.carry.data)
	next.past = make(audio.Buffer[float32], len(d.past))
	next.time = make(audio.Buffer[float32], len(d.time))
	next.output = make(audio.Buffer[float32], len(d.output))
	next.coefficients = make(audio.Buffer[float32], len(d.coefficients))
	next.fft = make([]complex128, len(d.fft))
	for i, plane := range d.past {
		next.past[i] = slices.Clone(plane)
		next.time[i] = make([]float32, len(d.time[i]))
		next.coefficients[i] = make([]float32, len(d.coefficients[i]))
	}
	return &next
}

func (d *Lossless) Clone() PacketDecoder[int32] {
	next := *d
	next.carry.data = slices.Clone(d.carry.data)
	next.pcm = make(audio.Buffer[int32], len(d.pcm))
	next.tile = make(audio.Buffer[int32], len(d.tile))
	next.channels = slices.Clone(d.channels)
	for i, ch := range d.channels {
		next.pcm[i] = make([]int32, len(d.pcm[i]))
		next.channels[i].filters = slices.Clone(ch.filters)
		for j, filter := range ch.filters {
			next.channels[i].filters[j] = filter.clone()
		}
	}
	next.multi = d.multi.clone()
	next.multiCurrent = slices.Clone(d.multiCurrent)
	for i, taps := range d.multiCurrent {
		next.multiCurrent[i] = slices.Clone(taps)
	}
	return &next
}

func (p losslessPredictor) clone() losslessPredictor {
	p.taps = slices.Clone(p.taps)
	p.history = slices.Clone(p.history)
	p.update = slices.Clone(p.update)
	return p
}

func (d *Voice) Clone() PacketDecoder[float32] {
	next := *d
	next.carry.data = slices.Clone(d.carry.data)
	next.excitation = slices.Clone(d.excitation)
	next.synth = slices.Clone(d.synth)
	next.filter.zeros = slices.Clone(d.filter.zeros)
	next.pcm[0] = nil
	return &next
}
