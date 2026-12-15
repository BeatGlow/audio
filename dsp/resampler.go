package dsp

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// PlanarResampler converts the sample rate of independent float64 channels
// with a causal Blackman-windowed sinc filter. It starts with silent history
// and delays the signal by half the filter length in input frames.
type PlanarResampler struct {
	weights [][]float64
	history [][]float64
	taps    int
	// window is the number of newest history frames the filter reads.
	window int
	// rows holds the coefficients of a Kaiser filter as float32, which halves
	// the memory streamed per output. Rounding to float32 changes each
	// coefficient by at most 6e-8 of its value.
	rows [][]float32
	// rows64 holds them as float64 when the table is small, which keeps
	// the rounding error of the coefficients below the stopband level.
	rows64  [][]float64
	write   int
	up      uint64
	step    uint64
	stepRem uint64
	phase   uint64
	needed  uint64
	delay   int
	// offset is the input time of output frame 0. Phases count in units of
	// 1/up of a frame from offset's fraction, which lies skew/fracDen of a
	// frame past the grid of the ratio; fracDen is up*offset.den.
	offset  resampleOffset
	skew    uint64
	fracDen uint64
	// cascade is set for a ratio of 2 or more, which two stages convert.
	cascade *kaiserCascade
}

// NewPlanarResampler designs a unity-gain filter with a stopband at the lower
// Nyquist frequency. The input and output rates must be positive and unequal.
// The filter has at most 32,766 coefficients per phase.
func NewPlanarResampler(inputRateHz, outputRateHz, passbandHz, channels int) (*PlanarResampler, error) {
	if inputRateHz <= 0 || outputRateHz <= 0 || inputRateHz == outputRateHz || channels <= 0 {
		return nil, fmt.Errorf("invalid resampling geometry: %d Hz to %d Hz, %d channels", inputRateHz, outputRateHz, channels)
	}
	nyquist := float64(min(inputRateHz, outputRateHz)) / 2
	transition := nyquist - float64(passbandHz)
	if passbandHz < 0 || transition <= 0 {
		return nil, fmt.Errorf("passband %d Hz needs a transition below %.1f Hz Nyquist", passbandHz, nyquist)
	}
	width := math.Ceil(6 * float64(inputRateHz) / transition)
	if width > 32_765 {
		return nil, fmt.Errorf("resampling transition %.1f Hz is too narrow for %d Hz input", transition, inputRateHz)
	}
	activeTaps := int(width) | 1
	taps := activeTaps + 1
	if channels > math.MaxInt/(2*taps*8) {
		return nil, fmt.Errorf("resampling history is too large for %d channels", channels)
	}
	divisor := gcd(inputRateHz, outputRateHz)
	up, down := outputRateHz/divisor, inputRateHz/divisor
	// Use every exact phase when it fits. For larger ratios the table includes
	// both endpoints of a regular fractional grid for interpolation.
	phaseLimit := min(513, (1<<20)/taps)
	entries, intervals := up, up
	if up > phaseLimit {
		entries, intervals = phaseLimit, phaseLimit-1
	}
	r := &PlanarResampler{
		weights: make([][]float64, entries),
		history: make([][]float64, channels),
		taps:    taps,
		window:  taps - 1,
		up:      uint64(up),
		step:    uint64(down / up),
		stepRem: uint64(down % up),
		needed:  1,
		delay:   activeTaps / 2,
		offset:  resampleOffset{den: 1},
		fracDen: uint64(up),
	}
	cutoff := (nyquist + float64(passbandHz)) / (2 * float64(inputRateHz))
	weights := make([]float64, entries*taps)
	for phase := range r.weights {
		row := weights[phase*taps : (phase+1)*taps]
		r.weights[phase] = row
		fraction := float64(phase) / float64(intervals)
		var sum float64
		for i := range row[:activeTaps] {
			row[i] = blackmanSincWeight(i, activeTaps, cutoff, fraction)
			sum += row[i]
		}
		for i := range row[:activeTaps] {
			row[i] /= sum
		}
	}
	history := make([]float64, channels*2*taps)
	for ch := range r.history {
		r.history[ch] = history[ch*2*taps : (ch+1)*2*taps]
	}
	return r, nil
}

// SeekFrame positions the filter for an output frame. seekInput positions
// the source at the first input frame required to rebuild the filter history.
func (r *PlanarResampler) SeekFrame(frame int64, seekInput func(int64) error) error {
	if r.cascade != nil {
		return r.cascade.seek(frame, seekInput)
	}
	if frame < 0 {
		return errors.New("invalid resampling seek frame")
	}
	var start int64
	var needed int
	var phase uint64
	var err error
	if r.offset.whole != 0 || r.offset.num != 0 {
		var input uint64
		input, phase, err = r.seekOffset(frame)
		needed = int(min(input+1, uint64(r.taps)))
		start = int64(input) - int64(needed-1)
	} else {
		start, needed, phase, err = resamplingSeek(frame, r.up, r.step*r.up+r.stepRem, r.taps)
	}
	if err != nil {
		return err
	}
	if err := seekInput(start); err != nil {
		return err
	}
	for _, history := range r.history {
		clear(history)
	}
	r.write, r.needed, r.phase = 0, uint64(needed), phase
	return nil
}

func resamplingSeek(frame int64, up, down uint64, taps int) (start int64, needed int, phase uint64, err error) {
	if frame < 0 {
		return 0, 0, 0, errors.New("invalid resampling seek frame")
	}
	hi, lo := bits.Mul64(uint64(frame), down)
	if hi >= up {
		return 0, 0, 0, errors.New("resampling seek frame overflow")
	}
	input, phase := bits.Div64(hi, lo, up)
	if input > math.MaxInt64 {
		return 0, 0, 0, errors.New("resampling seek frame overflow")
	}
	// Output frame k uses input floor(k*down/up) and a window ending at
	// that input frame. At the start of the stream, missing history is silent.
	needed = int(min(input+1, uint64(taps)))
	return int64(input) - int64(needed-1), needed, phase, nil
}

// Process copies as many resampled frames as fit in dst and reports the
// number of output and input frames used. Pass back any unconsumed input
// on the next call. A nil src can drain pending outputs from the last input
// frame without adding silence or extending the stream. All supplied planes
// on each side must have the same length and must not overlap.
func (r *PlanarResampler) Process(dst, src [][]float64) (written, consumed int, err error) {
	if r.cascade != nil {
		return r.cascade.process(dst, src)
	}
	if len(r.history) == 0 || len(dst) != len(r.history) || src != nil && len(src) != len(r.history) {
		return 0, 0, errors.New("dsp: incorrect number of resampling channels")
	}
	outFrames := len(dst[0])
	var available int
	if src != nil {
		available = len(src[0])
	}
	for ch := 1; ch < len(r.history); ch++ {
		if len(dst[ch]) != outFrames || src != nil && len(src[ch]) != available {
			return 0, 0, errors.New("dsp: ragged resampling buffer")
		}
	}
	for written < outFrames {
		for r.needed > 0 && consumed < available {
			for ch, history := range r.history {
				sample := src[ch][consumed]
				history[r.write], history[r.write+r.taps] = sample, sample
			}
			consumed++
			r.write++
			if r.write == r.taps {
				r.write = 0
			}
			r.needed--
		}
		if r.needed > 0 {
			break
		}
		r.writeFrame(dst, written)
		written++

		r.needed = r.step
		r.phase += r.stepRem
		if r.phase >= r.up {
			r.phase -= r.up
			r.needed++
		}
	}
	return written, consumed, nil
}

func (r *PlanarResampler) writeFrame(dst [][]float64, frame int) {
	index, remainder := r.phase, uint64(0)
	if uint64(r.entries()) != r.up {
		// The fraction is (den*phase + skew)/fracDen, a grid of
		// entries-1 intervals.
		hi, lo := bits.Mul64(r.offset.den*r.phase+r.skew, uint64(r.entries()-1))
		index, remainder = bits.Div64(hi, lo, r.fracDen)
	}
	if r.rows64 != nil {
		r.writeKaiserFrame64(dst, frame, int(index), remainder)
		return
	}
	if r.rows != nil {
		r.writeKaiserFrame(dst, frame, int(index), remainder)
		return
	}
	leftWeights := r.weights[index][:r.taps-1]
	if remainder == 0 {
		for ch, history := range r.history {
			dst[ch][frame] = dot(history[r.write:r.write+r.taps-1], leftWeights)
		}
		return
	}
	rightWeights := r.weights[index+1][:r.taps-1]
	leftGain := float64(r.up-remainder) / float64(r.up)
	rightGain := float64(remainder) / float64(r.up)
	for ch, history := range r.history {
		samples := history[r.write : r.write+r.taps-1]
		left := dot(samples, leftWeights)
		right := dot(samples, rightWeights)
		dst[ch][frame] = leftGain*left + rightGain*right
	}
}

func dot(samples, weights []float64) float64 {
	last := len(weights) - 1
	a := samples[last] * weights[last]
	var b float64
	for i := 0; i < last; i += 2 {
		a += samples[i] * weights[i]
		b += samples[i+1] * weights[i+1]
	}
	return a + b
}

func (r *PlanarResampler) entries() int {
	if r.rows64 != nil {
		return len(r.rows64)
	}
	if r.rows != nil {
		return len(r.rows)
	}
	return len(r.weights)
}
