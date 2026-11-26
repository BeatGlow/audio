package flac

import "github.com/BeatGlow/audio/internal/flac/i32"

// fixedCoeffs[order] holds the integer predictor coefficients for the FLAC fixed
// predictors. prediction = sum(coeff[i] * sample[n-1-i]).
var fixedCoeffs = [5][]int64{
	0: {},
	1: {1},
	2: {2, -1},
	3: {3, -3, 1},
	4: {4, -6, 4, -1},
}

// restoreFixedWide reconstructs dst[order:] in place from residuals using the fixed
// predictor of the given order (0..4). dst[:order] holds warmup samples.
func restoreFixedWide[T Sample](dst []T, order int) {
	coeffs := fixedCoeffs[order]
	for n := order; n < len(dst); n++ {
		var pred int64
		for i, c := range coeffs {
			pred += c * int64(dst[n-1-i])
		}
		dst[n] += T(pred)
	}
}

// restoreLPCWide reconstructs dst[len(coeffs):] in place from residuals using the
// quantized linear predictor. shift is the right shift applied to the sum.
// order is len(coeffs); it is accepted here for call-site clarity.
func restoreLPCWide[T Sample](dst []T, coeffs []int32, shift, order int) {
	_ = order // order == len(coeffs); kept for call-site clarity
	for n := len(coeffs); n < len(dst); n++ {
		var pred int64
		for i, c := range coeffs {
			pred += int64(c) * int64(dst[n-1-i])
		}
		dst[n] += T(pred >> uint(shift))
	}
}

// restoreFixed32 reconstructs the int32 subframe dst in place from its fixed-
// predictor residual of order `order` (1..4), the decode inverse of
// FixedResidualsDiff and the int32 analogue of RestoreFixed. On input dst holds
// [warmup | residual]; on output it holds the restored samples.
//
// It dispatches to the SIMD i32.Restore kernels (AVX2 on amd64, NEON on arm64,
// pure Go elsewhere or for short inputs), which reconstruct via cumulative-sum
// passes that are bit-identical to RestoreFixed's int64-accumulate-then-truncate
// loop (both reduce mod 2^32). The kernels run safely in place (dst aliases the
// residual).
//
// order must be in [1, 4]. Order 0 (residual == samples) needs no reconstruction
// and is handled by the caller, so it is rejected here rather than silently
// copying.
func restoreFixed32(dst []int32, order int) {
	switch order {
	case 1:
		i32.Restore1(dst, dst)
	case 2:
		i32.Restore2(dst, dst)
	case 3:
		i32.Restore3(dst, dst)
	case 4:
		i32.Restore4(dst, dst)
	default:
		panic("lpc: restoreFixed32 order out of range [1,4]")
	}
}

// restoreLPC32 reconstructs the int32 subframe dst in place from its quantized-
// LPC residual of order len(coeffs), the decode inverse of LPCResidualsEncode
// and the int32 analogue of RestoreLPC. On input dst holds [warmup | residual];
// on output it holds the restored samples. shift is FLAC's quantization
// right-shift and bps the subframe's sample width in bits (after wasted bits, and
// including the side-channel bit).
//
// When i32.LPCRestoreNarrowSafe(coeffs, bps, shift) holds, the prediction cannot
// leave int32 for samples within bps bits, so it runs i32.LPCRestoreNarrow, which
// accumulates in int32. Otherwise it runs i32.LPCRestore, which accumulates in
// int64. Either way the result is bit-identical to RestoreLPC for a valid
// subframe, whose samples all lie within bps bits. For a subframe with a sample
// outside bps bits the two paths agree up to and including the first such
// sample and can differ after it; the decoder rejects any subframe whose stored
// samples include one (decodeSubframeT in internal/frame), so the choice of
// route does not change decoded output. Small orders take specialized scalar kernels; higher
// orders use the SIMD kernel where one exists (AVX2, NEON) and the pure-Go
// recurrence otherwise. The cutovers are per architecture. It runs safely in
// place (dst aliases the residual).
func restoreLPC32(dst, coeffs []int32, shift, bps int) {
	if shift >= 0 && bps > 0 && i32.LPCRestoreNarrowSafe(coeffs, uint(bps), uint(shift)) {
		i32.LPCRestoreNarrow(dst, dst, coeffs, uint(shift))
		return
	}
	i32.LPCRestore(dst, dst, coeffs, uint(shift))
}
