package codec

import "context"

func reconstructAPEArchiveHigh(ctx context.Context, samples []int32, version int) error {
	if version < apeArchiveEarlyPredictorVersion {
		if err := filterAPEArchiveEarliestHigh(ctx, samples); err != nil {
			return err
		}
		return reconstructAPEArchiveEarliestNormal(ctx, samples)
	}
	if version < 3600 {
		return reconstructAPEArchiveHighEarly(ctx, samples)
	}
	const order = 16
	if len(samples) < 20 {
		return nil
	}

	// The first samples prime the delay line. Each subsequent sample
	// uses the recovered history and updates the weights for the next.
	var weights [order]int32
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
			prediction += weights[tap] * past
			if residual != 0 {
				weights[tap] -= direction * apeArchiveSign(past)
			}
		}
		samples[i] = residual - (prediction >> 9)
	}
	return applyAPEArchiveCascade(ctx, samples, order, 10)
}

// Early High applies a series of independent delay filters. Each pass
// consumes the previous pass's output and resets its adaptive gain.
func reconstructAPEArchiveHighEarly(ctx context.Context, samples []int32) error {
	if len(samples) < 8 {
		return nil
	}
	for lag := 2; lag <= 7; lag++ {
		var gain int32
		for i := lag; i < len(samples); i++ {
			if i%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			coded, delayed := samples[i], samples[i-lag]
			samples[i] = coded + ((gain * delayed) >> 12)
			if coded^delayed > 0 {
				gain += 12
			} else {
				gain -= 12
			}
		}
	}
	return applyAPEArchiveOldCascade(ctx, samples, 5)
}
