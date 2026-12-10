package audio

import "math"

// clampPCM is roundPCM for sums of integer samples with finite gains, which
// cannot be NaN. It returns the sample code minus the center. Ties round
// half away from zero, as in roundPCM (tag C).
//
// math.Round is not a single instruction on amd64. Truncating the magnitude
// plus the largest float64 below one half rounds half away from zero exactly
// for magnitudes below 2^52, and the integer conversion does the truncation.
func clampPCM(value, scale float64) int64 {
	magnitude := math.Abs(value)
	if magnitude > scale {
		magnitude = scale
	}
	code := int64(magnitude + belowHalf)
	if value < 0 {
		code = -code
	}
	return min(code, int64(scale)-1)
}

// belowHalf is the largest float64 below 0.5.
const belowHalf = 0.49999999999999994
