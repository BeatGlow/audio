package dts

import (
	"fmt"
	"math"
)

const (
	maxXLLPredictorOrder = 15
	xllPCMMinimum        = -(1 << 23)
	xllPCMMaximum        = 1<<23 - 1
)

// Q16 reflection coefficients from ETSI TS 102 114 V1.6.1, section 8.5.4.
var xllReflection = [...]uint16{
	0, 3070, 5110, 7140, 9156, 11154, 13132, 15085, 17010,
	18904, 20764, 22588, 24373, 26117, 27818, 29474, 31085, 32648,
	34164, 35631, 37049, 38418, 39738, 41008, 42230, 43404, 44530,
	45609, 46642, 47630, 48575, 49477, 50337, 51157, 51937, 52681,
	53387, 54059, 54697, 55302, 55876, 56421, 56937, 57426, 57888,
	58326, 58741, 59132, 59502, 59852, 60182, 60494, 60789, 61066,
	61328, 61576, 61809, 62029, 62236, 62431, 62615, 62788, 62951,
	63105, 63250, 63386, 63514, 63635, 63749, 63855, 63956, 64051,
	64140, 64224, 64302, 64376, 64446, 64512, 64573, 64631, 64686,
	64737, 64785, 64830, 64873, 64913, 64950, 64986, 65019, 65050,
	65079, 65107, 65133, 65157, 65180, 65202, 65222, 65241, 65259,
	65275, 65291, 65306, 65320, 65333, 65345, 65357, 65368, 65378,
	65387, 65396, 65405, 65413, 65420, 65427, 65434, 65440, 65446,
	65451, 65456, 65461, 65466, 65470, 65474, 65478, 65481, 65485,
	65488, 65491,
}

// inverseXLLPrediction reconstructs one channel and frequency band over a
// whole XLL access unit. Prediction history spans the packet's segments and
// starts again for each access unit.
func inverseXLLPrediction(samples []int32, reflection []int8, fixedOrder int) error {
	order := len(reflection)
	if order > maxXLLPredictorOrder || order > len(samples) ||
		fixedOrder < 0 || fixedOrder > maxXLLPredictorOrder || order != 0 && fixedOrder != 0 {
		return fmt.Errorf("%w: XLL predictor order", ErrInvalid)
	}
	if order == 0 {
		return inverseXLLFixed(samples, fixedOrder)
	}

	var coefficients [maxXLLPredictorOrder]int64
	for i, index := range reflection {
		magnitude := max(int(index), -int(index))
		if magnitude >= len(xllReflection) {
			return fmt.Errorf("%w: XLL reflection coefficient index %d", ErrInvalid, index)
		}
		k := int64(xllReflection[magnitude])
		if index < 0 {
			k = -k
		}
		// Update symmetric coefficients together, using their old values.
		for left, right := 0, i-1; left <= right; left, right = left+1, right-1 {
			a, b := coefficients[left], coefficients[right]
			coefficients[left] = a + roundXLLQ16(k*b)
			coefficients[right] = b + roundXLLQ16(k*a)
		}
		coefficients[i] = k
	}
	for i := order; i < len(samples); i++ {
		var dot int64
		for j, coefficient := range coefficients[:order] {
			dot += coefficient * int64(samples[i-1-j])
		}
		// Section 8.5.4 clips the prediction before residual subtraction.
		predicted := min(xllPCMMaximum, max(xllPCMMinimum, roundXLLQ16(dot)))
		value := int64(samples[i]) - predicted
		if value < xllPCMMinimum || value > xllPCMMaximum {
			return fmt.Errorf("%w: adaptive XLL prediction exceeds signed 24-bit range", ErrInvalid)
		}
		samples[i] = int32(value)
	}
	return nil
}

// Section 8.5.3 starts every cumulative sum at zero, including the
// higher-order differences.
func inverseXLLFixed(samples []int32, order int) error {
	if order == 0 {
		return nil
	}
	var sums [maxXLLPredictorOrder]int64
	for i, residual := range samples {
		value := int64(residual)
		for stage := range sums[:order] {
			value += sums[stage]
			if value < math.MinInt32 || value > math.MaxInt32 {
				return fmt.Errorf("%w: fixed XLL predictor overflow", ErrInvalid)
			}
			sums[stage] = value
		}
		if value < xllPCMMinimum || value > xllPCMMaximum {
			return fmt.Errorf("%w: fixed XLL prediction exceeds signed 24-bit range", ErrInvalid)
		}
		samples[i] = int32(value)
	}
	return nil
}

func roundXLLQ16(value int64) int64 {
	return (value + 1<<15) >> 16
}
