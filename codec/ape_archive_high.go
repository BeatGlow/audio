package codec

import "context"

func reconstructAPEArchiveHigh(ctx context.Context, samples []int32) error {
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
