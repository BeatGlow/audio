//go:build !amd64

package audio

import "math"

// clampPCM is roundPCM for sums of integer samples with finite gains, which
// cannot be NaN. It returns the sample code minus the center. Ties round
// half away from zero, as in roundPCM (tag C).
func clampPCM(value, scale float64) int64 {
	return int64(min(max(math.Round(value), -scale), scale-1))
}
