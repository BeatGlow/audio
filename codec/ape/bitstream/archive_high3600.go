package bitstream

import "context"

func reconstructAPEArchiveHigh3600(ctx context.Context, samples []int32) error {
	const order = 13
	if len(samples) < 16 {
		return nil
	}

	var delay, weights [order]int32
	var output int32
	for i, difference := range samples[:order] {
		delay[order-1-i] = difference
		output += difference
		samples[i] = output
	}
	first, olderFirst, oldestFirst := delay[0], delay[1], delay[2]
	second, olderSecond := delay[0], delay[1]
	directGain, slopeGain, curveGain := int32(16), int32(56), int32(64)
	linearGain, secondDirectGain := int32(370), int32(0)
	previousSecondSign := int32(1)

	for i, residual := range samples[order:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		// Each tap rounds its product at 32 bits. These taps negate the
		// product before rounding, which changes fractional predictions.
		biased := residual - 1
		filtered := biased
		direction := apeArchiveSign(biased)
		for tap, past := range delay {
			product := weights[tap] * past
			if tap == 1 || tap >= 9 {
				filtered += (-product) >> 8
			} else {
				filtered -= product >> 8
			}
			if biased != 0 {
				tapSign := int32(-1)
				if past > 0 || past == 0 && tap%2 != 0 {
					tapSign = 1
				}
				weights[tap] -= direction * tapSign
			}
		}
		copy(delay[1:], delay[:order-1])
		delay[0] = filtered

		slope := first - olderFirst
		curve := first - 8*(olderFirst-oldestFirst)
		nextFirst := filtered + ((directGain * first) >> 9) +
			((slopeGain * slope) >> 9) + ((curveGain * curve) >> 11)
		linear := 2*second - olderSecond
		nextSecond := nextFirst + ((linearGain * linear) >> 9) -
			((secondDirectGain * second) >> 10)
		output = nextSecond + ((31 * output) >> 5)

		directGain += apeArchiveEarlyStep(filtered, first)
		slopeGain += 2 * apeArchiveEarlyStep(filtered, slope)
		curveGain += apeArchiveEarlyStep(filtered, curve)
		firstSign := apeArchiveSign(nextFirst)
		linearGain += firstSign * apeArchiveSign(linear)
		secondDirectGain -= firstSign * previousSecondSign
		previousSecondSign = apeArchiveSign(nextSecond)

		first, olderFirst, oldestFirst = nextFirst, first, olderFirst
		second, olderSecond = nextSecond, second
		samples[i+order] = output
	}
	return nil
}
