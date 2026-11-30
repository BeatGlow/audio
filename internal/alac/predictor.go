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
	if p.order == 4 {
		p.restoreFour(samples, width)
		return
	}
	for i := warmup; i < len(samples); i++ {
		window := samples[i-p.order-1 : i]
		residual := samples[i]
		samples[i] = signed(uint64(residual+p.estimate(window)), width)
		p.adapt(window, residual)
	}
}

// restoreFour shares the four history differences between prediction and
// coefficient adaptation. Keep them oldest first for the adaptation pass.
func (p *predictor) restoreFour(samples []int64, width int) {
	coefficients := (*[4]int16)(p.coefficients[:4])
	var rounding int32
	if p.shift != 0 {
		rounding = 1 << (p.shift - 1)
	}
	for i := 5; i < len(samples); i++ {
		history := (*[5]int64)(samples[i-5 : i])
		base := history[0]
		d0, d1 := base-history[1], base-history[2]
		d2, d3 := base-history[3], base-history[4]
		sum := rounding - int32(d0)*int32(coefficients[3]) - int32(d1)*int32(coefficients[2]) -
			int32(d2)*int32(coefficients[1]) - int32(d3)*int32(coefficients[0])
		residual := samples[i]
		samples[i] = signed(uint64(residual+base+int64(sum>>p.shift)), width)
		if residual == 0 {
			continue
		}

		direction := sign(residual)
		remaining := residual*direction - adaptTap(&coefficients[3], d0, direction, p.shift)
		if remaining <= 0 {
			continue
		}
		remaining -= 2 * adaptTap(&coefficients[2], d1, direction, p.shift)
		if remaining <= 0 {
			continue
		}
		remaining -= 3 * adaptTap(&coefficients[1], d2, direction, p.shift)
		if remaining > 0 {
			coefficients[0] -= int16(direction * sign(d3))
		}
	}
}

func adaptTap(coefficient *int16, difference, direction int64, shift int) int64 {
	step := direction * sign(difference)
	*coefficient -= int16(step)
	return ((difference * step) >> shift) * direction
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
