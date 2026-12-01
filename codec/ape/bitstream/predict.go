package bitstream

import "math"

const apeFilterWindow = 512

type apeFilterSpec struct {
	order int
	shift uint
}

// Adaptive FIR stages in decoding order, by compression level.
var apeFilterSpecs = [5][]apeFilterSpec{
	nil,
	{{order: 16, shift: 11}},
	{{order: 64, shift: 11}},
	{{order: 32, shift: 10}, {order: 256, shift: 13}},
	{{order: 16, shift: 11}, {order: 256, shift: 13}, {order: 1280, shift: 15}},
}

type apeFilter struct {
	weights []int32
	history []int16
	steps   []int16
	pos     int
	shift   uint
	average int64
	legacy  bool
}

func (f *apeFilter) apply(residual int64, wide bool) int64 {
	order := len(f.weights)
	start := f.pos - order
	history := f.history[start:f.pos]
	steps := f.steps[start:f.pos]
	sign := apeSignStep(residual)
	var prediction int64
	for i, weight := range f.weights {
		prediction += int64(weight) * int64(history[i])
		weight += int32(sign) * int32(steps[i])
		if !wide {
			weight = int32(int16(weight))
		}
		f.weights[i] = weight
	}
	rounded := apeWrap(prediction+(1<<(f.shift-1)), wide)
	value := apeWrap(residual+(rounded>>f.shift), wide)
	f.history[f.pos] = int16(max(math.MinInt16, min(math.MaxInt16, value)))

	polarity := int16(apeTapStep(value))
	if f.legacy {
		f.steps[f.pos] = 4 * polarity
		f.steps[f.pos-4] >>= 1
	} else {
		magnitude := max(value, -value)
		var step int16
		switch {
		case magnitude > f.average*3:
			step = 32
		case magnitude > f.average*4/3:
			step = 16
		case magnitude > 0:
			step = 8
		}
		f.average += (magnitude - f.average) / 16
		f.steps[f.pos] = polarity * step
		f.steps[f.pos-1] >>= 1
		f.steps[f.pos-2] >>= 1
	}
	f.steps[f.pos-8] >>= 1
	f.pos++
	if f.pos == len(f.history) {
		copy(f.history, f.history[f.pos-order:])
		copy(f.steps, f.steps[f.pos-order:])
		f.pos = order
	}
	return value
}

type apePredictor struct {
	filters      []apeFilter
	ownWeights   [4]int64
	crossWeights [5]int64
	ownTaps      [4]int64
	crossTaps    [5]int64
	lastOutput   int64
	lastCross    int64
	legacy       bool
}

func newAPEPredictor(level, version int) apePredictor {
	specs := apeFilterSpecs[level]
	p := apePredictor{
		filters:    make([]apeFilter, len(specs)),
		ownWeights: [4]int64{360, 317, -109, 98},
		legacy:     version < 3950,
	}
	for i, spec := range specs {
		p.filters[i] = apeFilter{
			weights: make([]int32, spec.order),
			history: make([]int16, spec.order+apeFilterWindow),
			steps:   make([]int16, spec.order+apeFilterWindow),
			pos:     spec.order,
			shift:   spec.shift,
			legacy:  version < 3980 && level != 4,
		}
	}
	return p
}

func (p *apePredictor) decode(residual, cross int64, wide bool) int64 {
	for i := range p.filters {
		residual = p.filters[i].apply(residual, wide)
	}

	// Adaptation uses the full residual sign and the sign of each
	// prediction tap's low 32 bits.
	sign := apeSignStep(residual)
	var own int64
	for i, tap := range p.ownTaps {
		own += p.ownWeights[i] * tap
		step := apeTapStep(tap)
		if p.legacy && tap == 0 {
			// Before 3.95 the tap sign treated zero as nonnegative.
			step = -1
		}
		p.ownWeights[i] += sign * step
	}
	prediction := apeWrap(own, wide) >> 9
	if !p.legacy {
		other := p.crossPrediction(cross, sign, wide)
		prediction = apeWrap(own+(apeWrap(other, wide)>>1), wide) >> 10
	}
	value := apeWrap(residual+prediction, wide)
	copy(p.ownTaps[2:], p.ownTaps[1:])
	p.ownTaps[1] = apeWrap(value-p.ownTaps[0], wide)
	p.ownTaps[0] = value
	p.lastOutput = apeWrap(value+apeFirstOrder(p.lastOutput, wide), wide)
	return p.lastOutput
}

func (p *apePredictor) crossPrediction(cross, sign int64, wide bool) int64 {
	crossFiltered := apeWrap(cross-apeFirstOrder(p.lastCross, wide), wide)
	p.lastCross = cross
	copy(p.crossTaps[2:], p.crossTaps[1:])
	p.crossTaps[1] = apeWrap(crossFiltered-p.crossTaps[0], wide)
	p.crossTaps[0] = crossFiltered
	var prediction int64
	for i, tap := range p.crossTaps {
		prediction += p.crossWeights[i] * tap
		p.crossWeights[i] += sign * apeTapStep(tap)
	}
	return prediction
}

func apeFirstOrder(sample int64, wide bool) int64 {
	return apeWrap(sample*31, wide) >> 5
}

// The accumulator wraps at 32 bits for PCM depths below 32.
func apeWrap(value int64, wide bool) int64 {
	if wide {
		return value
	}
	return int64(int32(value))
}

// APE checks zero at full precision before extracting the low word's sign.
func apeTapStep(value int64) int64 {
	if value == 0 {
		return 0
	}
	if int32(value) < 0 {
		return 1
	}
	return -1
}

func apeSignStep(value int64) int64 {
	switch {
	case value < 0:
		return 1
	case value > 0:
		return -1
	default:
		return 0
	}
}
