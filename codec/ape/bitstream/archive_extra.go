package bitstream

import "context"

func reconstructAPEArchiveExtra(ctx context.Context, samples []int32, version int) error {
	if version < 3600 {
		if err := filterAPEArchiveEarliestHigh(ctx, samples); err != nil {
			return err
		}
		return reconstructAPEArchiveEarliestNormal(ctx, samples)
	}
	if version < 3800 {
		return reconstructAPEArchiveHigh(ctx, samples, version)
	}

	order, shift, secondShift := 128, uint(11), uint(10)
	if version >= 3830 {
		order, shift, secondShift = 256, 12, 11
	}
	if len(samples) < order+6 {
		return nil
	}

	if version >= 3830 {
		if err := filterAPEArchiveExtraResiduals(ctx, samples[order:]); err != nil {
			return err
		}
	}
	if err := filterAPEArchiveExtraDifferences(ctx, samples, order, shift); err != nil {
		return err
	}
	return applyAPEArchiveCascade(ctx, samples, order, secondShift)
}

// The short filter starts with an empty delay line and retains the coded
// values. The longer filter uses reconstructed samples and its frame prefix.
func filterAPEArchiveExtraResiduals(ctx context.Context, samples []int32) error {
	var weights, history [8]int32
	for i, residual := range samples {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		var prediction int32
		direction := apeArchiveSign(residual)
		for tap, past := range history[:] {
			prediction += weights[tap] * past
			if residual != 0 {
				weights[tap] -= direction * apeArchiveSign(past)
			}
		}
		samples[i] = residual - (prediction >> 9)
		copy(history[1:], history[:])
		history[0] = residual
	}
	return nil
}

func filterAPEArchiveExtraDifferences(ctx context.Context, samples []int32, order int, shift uint) error {
	var weights [256]int16
	for i := order; i < len(samples); i++ {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		residual := samples[i]
		direction := apeArchiveSign(residual)
		var prediction int32
		for tap, past := range samples[i-order : i] {
			// The dot product uses the low 16 bits of the sample, but
			// the update uses the sign of the recovered 32-bit sample.
			prediction += int32(weights[tap]) * int32(int16(past))
			if residual != 0 {
				weights[tap] -= int16(direction * apeArchiveSign(past))
			}
		}
		samples[i] = residual - (prediction >> shift)
	}
	return nil
}

// Older Extra High puts the two independent delay taps in each pair through
// separate passes. Zero denotes an unused tap.
func filterAPEArchiveExtraOffset(ctx context.Context, samples []int32, lag, warmup int, direction int32, adaptive bool) error {
	if lag == 0 {
		return nil
	}

	gain := int32(512)
	for i := warmup; i < len(samples); i++ {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		residual, delayed := samples[i], samples[i-lag]
		prediction := delayed >> 3
		if adaptive {
			prediction = (gain * delayed) >> 12
			if residual^delayed > 0 {
				gain += 8 * direction
			} else {
				gain -= 8 * direction
			}
		}
		samples[i] = residual + direction*prediction
	}
	return nil
}

// Starting in 3.60, both delays of a pair share one pass and each
// prediction rounds before the two terms are combined.
func filterAPEArchiveExtraPair(ctx context.Context, samples []int32, positiveLag, negativeLag int) error {
	if positiveLag == 0 || negativeLag == 0 {
		return nil
	}

	positiveGain, negativeGain := int32(64), int32(64)
	for i := 64; i < len(samples); i++ {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		residual := samples[i]
		positive, negative := samples[i-positiveLag], samples[i-negativeLag]
		samples[i] = residual + ((positiveGain * positive) >> 9) - ((negativeGain * negative) >> 9)
		if residual^positive > 0 {
			positiveGain++
		} else {
			positiveGain--
		}
		if residual^negative > 0 {
			negativeGain--
		} else {
			negativeGain++
		}
	}
	return nil
}

// The two higher-order stages use the first eight differences as their
// initial histories. Each stage adapts against its own input.
func filterAPEArchiveEarliestHigh(ctx context.Context, samples []int32) error {
	if len(samples) < 32 {
		return nil
	}

	quintic := [5]int32{samples[7], samples[6], samples[5], samples[4], samples[3]}
	quartic := [4]int32{samples[7], samples[6], samples[5], samples[4]}
	var quinticGain, quarticGain int32

	for i, residual := range samples[apeArchiveEarlyWarmup:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		quinticPrediction := 5*quintic[0] - 10*quintic[1] + 12*quintic[2] - 7*quintic[3] + quintic[4]
		nextQuintic := residual + ((quinticGain * quinticPrediction) >> 12)
		quarticPrediction := 4*(quartic[0]+quartic[2]) - 6*quartic[1] - quartic[3]
		nextQuartic := nextQuintic + ((quarticGain * quarticPrediction) >> 12)

		quinticGain += apeArchiveEarlyStep(residual, quinticPrediction)
		quarticGain += 2 * apeArchiveEarlyStep(nextQuintic, quarticPrediction)
		quintic = [5]int32{nextQuintic, quintic[0], quintic[1], quintic[2], quintic[3]}
		quartic = [4]int32{nextQuartic, quartic[0], quartic[1], quartic[2]}
		samples[i+apeArchiveEarlyWarmup] = nextQuartic
	}
	return nil
}
