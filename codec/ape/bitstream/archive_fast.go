package bitstream

import "context"

// Fast compression seeds a two-tap predictor with two PCM samples. Its
// adaptive gain follows the signed XOR of the prediction and residual,
// then the recovered difference is integrated into the output sample.
func reconstructAPEArchiveFast(ctx context.Context, samples []int32) error {
	if len(samples) <= 2 {
		return nil
	}
	older, previous := samples[0], samples[1]
	output, weight := previous, int32(375)
	for i, residual := range samples[2:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		prediction := 2*previous - older
		difference := residual + ((prediction * weight) >> 9)
		if prediction^residual > 0 {
			weight++
		} else {
			weight--
		}
		older, previous = previous, difference
		output += difference
		samples[i+2] = output
	}
	return nil
}
