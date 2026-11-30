package alac

const deltaOrder = 31

type predictor struct {
	coefficients [deltaOrder]int16 // Most recent sample first.
	order        int
	shift        int
	mode         int
	riceFactor   uint32
}

func (p *predictor) estimate(history []int64) int64 {
	base := history[0]
	// The ALAC filter accumulates in a signed 32-bit register.
	var sum int32
	for i, coefficient := range p.coefficients[:p.order] {
		sum += int32(history[len(history)-1-i]-base) * int32(coefficient)
	}
	if p.shift != 0 {
		sum += 1 << (p.shift - 1)
	}
	return base + int64(sum>>p.shift)
}

func (p *predictor) adapt(history []int64, residual int64) {
	if residual == 0 {
		return
	}
	direction := sign(residual)
	remaining := residual * direction
	base := history[0]
	// Walk the coefficients from oldest to newest until the correction
	// accounts for the residual.
	for i := p.order - 1; i >= 0 && remaining > 0; i-- {
		difference := base - history[len(history)-1-i]
		step := direction * sign(difference)
		p.coefficients[i] -= int16(step)
		remaining -= int64(p.order-i) * ((difference * step) >> p.shift) * direction
	}
}

func sign(value int64) int64 {
	return (value >> 63) | int64(uint64(-value)>>63)
}

func integrate(samples []int64, width int) {
	for i := 1; i < len(samples); i++ {
		samples[i] = signed(uint64(samples[i]+samples[i-1]), width)
	}
}

func (p predictor) restore(samples []int64, width int) {
	if p.mode != 0 {
		integrate(samples, width)
	}

	switch p.order {
	case 0:
		return
	case deltaOrder:
		integrate(samples, width)
		return
	}

	warmup := min(p.order+1, len(samples))
	integrate(samples[:warmup], width)
	for i := warmup; i < len(samples); i++ {
		window := samples[i-p.order-1 : i]
		residual := samples[i]
		samples[i] = signed(uint64(residual+p.estimate(window)), width)
		p.adapt(window, residual)
	}
}

func (p predictor) subtract(input, residuals []int64, width int) {
	if p.order == 0 {
		copy(residuals, input)
		return
	}
	warmup := len(input)
	if p.order != deltaOrder {
		warmup = min(warmup, p.order+1)
	}
	residuals[0] = input[0]
	for i := 1; i < warmup; i++ {
		residuals[i] = signed(uint64(input[i]-input[i-1]), width)
	}
	for i := warmup; i < len(input); i++ {
		window := input[i-p.order-1 : i]
		residual := signed(uint64(input[i]-p.estimate(window)), width)
		residuals[i] = residual
		p.adapt(window, residual)
	}
}
