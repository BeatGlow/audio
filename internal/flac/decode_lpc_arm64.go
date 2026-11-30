//go:build arm64 && !purego

package flac

// restoreLPCTranspose evaluates RFC 9639 section 9.2.6 by keeping the
// weighted sums for upcoming samples. Each reconstructed sample adds
// a scaled coefficient vector to these pending sums.
func restoreLPCTranspose[T frameSample](samples []T, coefficients []int64, shift, width uint) (bool, error) {
	order := len(coefficients)
	if width > 32 || order < 2 || order > 12 || len(samples)-order < 64 {
		return false, nil
	}
	var taps [12]int32
	var pending [12]int64
	for j, coefficient := range coefficients {
		if j != 0 {
			taps[j-1] = int32(coefficient)
		}
		for index := order - 1 - j; index < order; index++ {
			// The sample at index supplies tap j at index+j+1.
			pending[index+j+1-order] += int64(samples[index]) * coefficient
		}
	}
	limit := int64(1) << (width - 1)
	initial := pending[0]
	copy(pending[:], pending[1:])
	pending[len(pending)-1] = 0
	groups := (order + 2) / 4
	var valid bool
	switch residuals := any(samples[order:]).(type) {
	case []int32:
		switch groups {
		case 1:
			valid = restoreTranspose4ARM64x32(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		case 2:
			valid = restoreTranspose8ARM64x32(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		case 3:
			valid = restoreTranspose12ARM64x32(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		}
	case []int64:
		switch groups {
		case 1:
			valid = restoreTranspose4ARM64(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		case 2:
			valid = restoreTranspose8ARM64(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		case 3:
			valid = restoreTranspose12ARM64(residuals, &pending, &taps, shift, limit, coefficients[0], initial)
		}
	}
	if !valid {
		return true, ErrSampleOutOfRange
	}
	return true, nil
}

//go:noescape
func restoreTranspose4ARM64(residuals []int64, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)

//go:noescape
func restoreTranspose8ARM64(residuals []int64, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)

//go:noescape
func restoreTranspose12ARM64(residuals []int64, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)

//go:noescape
func restoreTranspose4ARM64x32(residuals []int32, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)

//go:noescape
func restoreTranspose8ARM64x32(residuals []int32, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)

//go:noescape
func restoreTranspose12ARM64x32(residuals []int32, pending *[12]int64, coefficients *[12]int32, shift uint, limit, first, initial int64) (valid bool)
