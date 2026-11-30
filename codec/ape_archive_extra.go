package codec

import "context"

func reconstructAPEArchiveExtra(ctx context.Context, samples []int32, version int) error {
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
