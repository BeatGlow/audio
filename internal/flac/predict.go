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

// restoreFixedWide reconstructs dst in place by integrating the residual
// into the warm-up differences. The warm-up samples seed the differences,
// which stay in registers for a single pass over the residuals.
func restoreFixedWide[T Sample](dst []T, order int) {
	switch order {
	case 1:
		sample := dst[0]
		tail := dst[1:]
		for i, residual := range tail {
			sample += residual
			tail[i] = sample
		}
	case 2:
		sample := dst[1]
		delta1 := sample - dst[0]
		tail := dst[2:]
		for i, residual := range tail {
			delta1 += residual
			sample += delta1
			tail[i] = sample
		}
	case 3:
		sample := dst[2]
		delta1 := sample - dst[1]
		delta2 := delta1 - (dst[1] - dst[0])
		tail := dst[3:]
		for i, residual := range tail {
			delta2 += residual
			delta1 += delta2
			sample += delta1
			tail[i] = sample
		}
	case 4:
		sample := dst[3]
		delta1 := sample - dst[2]
		previousDelta1 := dst[2] - dst[1]
		delta2 := delta1 - previousDelta1
		delta3 := delta2 - (previousDelta1 - (dst[1] - dst[0]))
		tail := dst[4:]
		for i, residual := range tail {
			delta3 += residual
			delta2 += delta3
			delta1 += delta2
			sample += delta1
			tail[i] = sample
		}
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
// restoreFixed validates the order and handles order 0 before dispatching.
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
