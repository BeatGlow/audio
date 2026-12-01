package bitstream

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio/codec/ape/header"
)

const apeArchiveEarlyPredictorVersion = 3320
const apeArchiveEarlyWarmup = 8

func reconstructAPEArchive(ctx context.Context, h header.Header, x, y []int32) error {
	switch h.Level {
	case 0:
		predict := reconstructAPEArchiveFast
		if h.Version < apeArchiveEarlyPredictorVersion {
			predict = reconstructAPEArchiveOldFast
		}
		if err := predict(ctx, x); err != nil {
			return err
		}
		return predict(ctx, y)
	case 1:
		if err := reconstructAPEArchiveNormal(ctx, x, h.Version); err != nil {
			return err
		}
		return reconstructAPEArchiveNormal(ctx, y, h.Version)
	case 2:
		if err := reconstructAPEArchiveHigh(ctx, x, h.Version); err != nil {
			return err
		}
		return reconstructAPEArchiveHigh(ctx, y, h.Version)
	case 3:
		if err := reconstructAPEArchiveExtra(ctx, x, h.Version); err != nil {
			return err
		}
		return reconstructAPEArchiveExtra(ctx, y, h.Version)
	default:
		return fmt.Errorf("ape: unsupported predictor for version %d and compression level %d", h.Version, (h.Level+1)*1000)
	}
}

// The original Fast predictor operates directly on PCM. Frames shorter than
// 32 samples contain raw samples, and longer frames begin with eight
// differences that are integrated before starting adaptive prediction.
func reconstructAPEArchiveOldFast(ctx context.Context, samples []int32) error {
	if len(samples) < 32 {
		return nil
	}
	integrateAPEArchiveDifferences(samples[:apeArchiveEarlyWarmup])

	weight := int32(4000)
	for i, residual := range samples[apeArchiveEarlyWarmup:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		index := i + apeArchiveEarlyWarmup
		prediction := 2*samples[index-1] - samples[index-2]
		samples[index] = residual + ((weight * prediction) >> 12)
		weight += 4 * apeArchiveEarlyStep(residual, prediction)
	}
	return nil
}

func integrateAPEArchiveDifferences(samples []int32) {
	for i := 1; i < len(samples); i++ {
		samples[i] += samples[i-1]
	}
}

func apeArchiveEarlyStep(input, prediction int32) int32 {
	if input == 0 {
		return 0
	}
	if (input > 0) == (prediction > 0) {
		return 1
	}
	return -1
}

// Normal uses different priming histories and adaptive stages across the
// three archival predictor generations.
func reconstructAPEArchiveNormal(ctx context.Context, samples []int32, version int) error {
	if version < apeArchiveEarlyPredictorVersion {
		return reconstructAPEArchiveEarliestNormal(ctx, samples)
	}
	if len(samples) < 8 {
		return nil
	}
	if version < 3800 {
		return applyAPEArchiveOldCascade(ctx, samples, 5)
	}
	return applyAPEArchiveCascade(ctx, samples, 4, 10)
}

// The first Normal cascade primes both predictors with eight differences.
// The cubic and linear stages each retain their own recovered differences.
func reconstructAPEArchiveEarliestNormal(ctx context.Context, samples []int32) error {
	if len(samples) < 32 {
		return nil
	}
	warmup := samples[:apeArchiveEarlyWarmup]
	cubic := [3]int32{warmup[7], warmup[6], warmup[5]}
	linear := [2]int32{warmup[7], warmup[6]}
	integrateAPEArchiveDifferences(warmup)
	output := warmup[7]
	cubicGain, linearGain, outputGain := int32(300), int32(3000), int32(3900)

	for i, residual := range samples[apeArchiveEarlyWarmup:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		cubicPrediction := 3*(cubic[0]-cubic[1]) + cubic[2]
		nextCubic := residual + ((cubicGain * cubicPrediction) >> 12)
		linearPrediction := 2*linear[0] - linear[1]
		nextLinear := nextCubic + ((linearGain * linearPrediction) >> 12)
		nextOutput := nextLinear + ((outputGain * output) >> 12)

		cubicGain += 4 * apeArchiveEarlyStep(residual, cubicPrediction)
		linearGain += 12 * apeArchiveEarlyStep(nextCubic, linearPrediction)
		outputGain += apeArchiveEarlyStep(nextLinear, output)

		cubic = [3]int32{nextCubic, cubic[0], cubic[1]}
		linear = [2]int32{nextLinear, linear[0]}
		output = nextOutput
		samples[i+apeArchiveEarlyWarmup] = output
	}
	return nil
}

func applyAPEArchiveCascade(ctx context.Context, samples []int32, warmup int, secondShift uint) error {
	return applyAPEArchiveTwoStage(ctx, samples, warmup, secondShift, false)
}

func applyAPEArchiveTwoStage(ctx context.Context, samples []int32, warmup int, secondShift uint, high3700 bool) error {
	predictor := newAPEArchiveCascade()
	predictor.high3700 = high3700
	var output int32
	for i, difference := range samples[:warmup] {
		predictor.seed(difference)
		output += difference
		samples[i] = output
	}
	for i, residual := range samples[warmup:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		difference := predictor.predict(residual, secondShift)
		output = difference + ((31 * output) >> 5)
		samples[i+warmup] = output
	}
	return nil
}

// The cascade keeps separate histories of the differences recovered by its
// two adaptive stages. Each stage uses its own input to update its weights.
type apeArchiveCascade struct {
	firstHistory  [3]int32
	secondHistory [2]int32
	firstWeights  [3]int32
	secondWeights [2]int32
	high3700      bool
}

func newAPEArchiveCascade() apeArchiveCascade {
	return apeArchiveCascade{
		firstWeights:  [3]int32{358, -742, 512},
		secondWeights: [2]int32{1480, -740},
	}
}

func (p *apeArchiveCascade) seed(difference int32) {
	p.advance(difference, difference)
}

func (p *apeArchiveCascade) advance(first, second int32) {
	p.firstHistory = [3]int32{first, p.firstHistory[0], p.firstHistory[1]}
	p.secondHistory = [2]int32{second, p.secondHistory[0]}
}

func (p *apeArchiveCascade) predict(residual int32, secondShift uint) int32 {
	a, b, c := p.firstHistory[0], p.firstHistory[1], p.firstHistory[2]
	u, v := p.secondHistory[0], p.secondHistory[1]
	first := residual + ((p.firstWeights[0]*a + p.firstWeights[1]*b + p.firstWeights[2]*c) >> 11)
	second := first + ((p.secondWeights[0]*u + p.secondWeights[1]*v) >> secondShift)

	if residual != 0 {
		direction := apeArchiveSign(residual)
		direct := 4 * direction * p.firstSign(a)
		slope := 8 * direction * p.firstSign(a-b)
		curve := direction * p.firstSign(a-8*(b-c))
		p.firstWeights[0] += direct + slope + curve
		p.firstWeights[1] -= slope + 8*curve
		p.firstWeights[2] += 8 * curve
	}
	if first != 0 || p.high3700 {
		direction := apeArchiveSign(first)
		direct := direction * apeArchiveSign(u)
		slope := 2 * direction * apeArchiveSign(2*u-v)
		p.secondWeights[0] += direct + 2*slope
		p.secondWeights[1] -= slope
	}
	p.advance(first, second)
	return second
}

func (p *apeArchiveCascade) firstSign(value int32) int32 {
	if value == 0 && p.high3700 {
		return -1
	}
	return apeArchiveSign(value)
}

func apeArchiveSign(value int32) int32 {
	if value < 0 {
		return -1
	}
	return 1
}

// Before 3.80, each stage rounds its prediction separately and adapts a
// scalar gain. The last stage uses the preceding PCM sample as its history.
func applyAPEArchiveOldCascade(ctx context.Context, samples []int32, warmup int) error {
	directGain, curveGain, cubicGain, linearGain, outputGain := int32(0), int32(64), int32(28), int32(370), int32(3900)
	var direct, output int32
	var curve [5]int32
	var cubic [3]int32
	var linear [2]int32

	for i, difference := range samples[:warmup] {
		direct = difference
		curve = [5]int32{difference, curve[0], curve[1], curve[2], curve[3]}
		cubic = [3]int32{difference, cubic[0], cubic[1]}
		linear = [2]int32{difference, linear[0]}
		output += difference
		samples[i] = output
	}
	for i, residual := range samples[warmup:] {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		nextDirect := residual + ((directGain * direct) >> 8)
		curvePrediction := curve[0] - 8*(curve[1]-curve[2]) - curve[3] + curve[4]
		nextCurve := nextDirect + ((curveGain * curvePrediction) >> 11)
		cubicPrediction := 3*(cubic[0]-cubic[1]) + cubic[2]
		nextCubic := nextCurve + ((cubicGain * cubicPrediction) >> 9)
		linearPrediction := 2*linear[0] - linear[1]
		nextLinear := nextCubic + ((linearGain * linearPrediction) >> 9)
		nextOutput := nextLinear + ((outputGain * output) >> 12)

		directGain += apeArchiveOldStep(residual, direct)
		curveGain += apeArchiveOldStep(nextDirect, curvePrediction)
		cubicGain += apeArchiveOldStep(nextCurve, cubicPrediction)
		linearGain += apeArchiveOldStep(nextCubic, linearPrediction)
		outputGain += apeArchiveOldStep(nextLinear, output)

		direct = nextDirect
		curve = [5]int32{nextCurve, curve[0], curve[1], curve[2], curve[3]}
		cubic = [3]int32{nextCubic, cubic[0], cubic[1]}
		linear = [2]int32{nextLinear, linear[0]}
		output = nextOutput
		samples[i+warmup] = output
	}
	return nil
}

func apeArchiveOldStep(input, prediction int32) int32 {
	// Equal inputs take the decreasing branch, including two zeroes.
	if input^prediction > 0 {
		return 1
	}
	return -1
}
