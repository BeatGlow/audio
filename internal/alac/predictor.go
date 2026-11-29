/*
   Copyright Mycophonic.
   Portions Copyright (c) 2011 Apple Inc. All rights reserved.

   Ported from dp_dec.c of the Apple Lossless Audio Codec reference
   implementation, licensed under the Apache License, Version 2.0.

   Modified for BeatGlow.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package alac

// Dynamic predictor (inverse linear prediction).
// Ported from dp_dec.c.

const (
	// MaxCoefs is the maximum predictor order (5-bit field).
	MaxCoefs = 32

	// NumActiveDelta triggers first-order delta decode mode.
	NumActiveDelta = 31

	// UnusedHeaderBits is the unused header field size in SCE/CPE (spec-defined).
	UnusedHeaderBits = 12
)

// signOfInt returns +1 for positive, -1 for negative, 0 for zero.
func signOfInt(val int32) int32 {
	// #nosec G115 -- -val reinterpreted unsigned so the shift brings its sign bit down (sign_of_int)
	negiShift := int32(uint32(-val) >> 31) //nolint:mnd // the 32-bit sign bit, as Apple's sign_of_int

	return negiShift | (val >> 31) //nolint:mnd // the 32-bit sign bit, as Apple's sign_of_int
}

// UnpcBlock reverses the linear prediction encoding.
// pc1 contains the entropy-decoded prediction residuals (input).
// out receives the reconstructed sample values (output).
// pc1 and out may be the same slice for in-place operation (numActive==31 mode).
func UnpcBlock(pc1, out []int32, num int, coefs []int16, numActive int32, chanBits, denShift uint32) {
	chanShift := uint32(32) - chanBits

	var denHalf int32
	if denShift > 0 {
		denHalf = 1 << (denShift - 1)
	}

	if num <= 0 {
		return
	}

	out[0] = pc1[0]

	if numActive == 0 {
		if num > 1 && &pc1[0] != &out[0] {
			copy(out[1:num], pc1[1:num])
		}

		return
	}

	if numActive == NumActiveDelta {
		// Simple first-order delta decode.
		prev := out[0]
		for idx := 1; idx < num; idx++ {
			del := pc1[idx] + prev
			prev = (del << chanShift) >> chanShift
			out[idx] = prev
		}

		return
	}

	// Warm-up phase: build predictor with growing coefficient set. A frame
	// shorter than the coefficient count ends the warm-up early, as ffmpeg's
	// lpc_prediction does; dp_dec.c assumes the frame is the longer.
	for idx := 1; idx <= int(numActive) && idx < num; idx++ {
		del := pc1[idx] + out[idx-1]
		out[idx] = (del << chanShift) >> chanShift
	}

	switch numActive {
	case 4:
		unpcBlock4(pc1, out, num, coefs, chanShift, denShift, denHalf)
	case 5:
		unpcBlock5(pc1, out, num, coefs, chanShift, denShift, denHalf)
	case 6:
		unpcBlock6(pc1, out, num, coefs, chanShift, denShift, denHalf)
	case 8:
		unpcBlock8(pc1, out, num, coefs, chanShift, denShift, denHalf)
	default:
		lim := int(numActive) + 1
		unpcBlockGeneral(pc1, out, num, coefs, numActive, lim, chanShift, denShift, denHalf)
	}
}

// unpcBlock4 is the optimized predictor for numActive == 4.
//
//revive:disable:argument-limit
//nolint:gocognit // unpc_block's unrolled numActive == 4 path (dp_dec.c): the adaptive predictor's own branching
func unpcBlock4(pc1, out []int32, num int, coefs []int16, chanShift, denShift uint32, denHalf int32) {
	const lim = 5 // numActive(4) + 1

	// BCE: reslice to exact length so compiler knows bounds for forward and backward indexing.
	_ = coefs[3]
	pc1 = pc1[:num:num]
	out = out[:num:num]

	coef0 := int32(coefs[0])
	coef1 := int32(coefs[1])
	coef2 := int32(coefs[2])
	coef3 := int32(coefs[3])

	if num <= lim {
		return
	}
	p0, p1, p2, p3, p4 := out[0], out[1], out[2], out[3], out[4]
	for idx := lim; idx < num; idx++ {
		top := p0

		diff0 := top - p4
		diff1 := top - p3
		diff2 := top - p2
		diff3 := top - p1

		sum1 := (denHalf - coef0*diff0 - coef1*diff1 - coef2*diff2 - coef3*diff3) >> denShift

		del := pc1[idx]
		del0 := del
		direction := del >> 31
		del += top + sum1

		value := (del << chanShift) >> chanShift
		out[idx] = value
		p0, p1, p2, p3, p4 = p1, p2, p3, p4, value

		if del0 != 0 {
			sgn := (signOfInt(diff3) ^ direction) - direction
			coef3 -= sgn
			del0 -= 1 * ((sgn * diff3) >> denShift)
			if del0^direction <= direction {
				goto store4
			}
			sgn = (signOfInt(diff2) ^ direction) - direction
			coef2 -= sgn
			del0 -= 2 * ((sgn * diff2) >> denShift)
			if del0^direction <= direction {
				goto store4
			}
			sgn = (signOfInt(diff1) ^ direction) - direction
			coef1 -= sgn
			del0 -= 3 * ((sgn * diff1) >> denShift)
			if del0^direction <= direction {
				goto store4
			}
			sgn = (signOfInt(diff0) ^ direction) - direction
			coef0 -= sgn
		}

	store4:
	}

	coefs[0] = int16(coef0) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[1] = int16(coef1) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[2] = int16(coef2) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[3] = int16(coef3) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
}

// unpcBlock5 is the optimized predictor for numActive == 5.
//
//nolint:gocognit // unpc_block's unrolled numActive == 5 path (dp_dec.c): the adaptive predictor's own branching
func unpcBlock5(pc1, out []int32, num int, coefs []int16, chanShift, denShift uint32, denHalf int32) {
	const lim = 6 // numActive(5) + 1

	// BCE: reslice to exact length so compiler knows bounds for forward and backward indexing.
	_ = coefs[4]
	pc1 = pc1[:num:num]
	out = out[:num:num]

	coef0 := int32(coefs[0])
	coef1 := int32(coefs[1])
	coef2 := int32(coefs[2])
	coef3 := int32(coefs[3])
	coef4 := int32(coefs[4])

	if num <= lim {
		return
	}
	p0, p1, p2, p3, p4, p5 := out[0], out[1], out[2], out[3], out[4], out[5]
	for idx := lim; idx < num; idx++ {
		top := p0

		diff0 := top - p5
		diff1 := top - p4
		diff2 := top - p3
		diff3 := top - p2
		diff4 := top - p1

		sum1 := (denHalf - coef0*diff0 - coef1*diff1 - coef2*diff2 - coef3*diff3 - coef4*diff4) >> denShift

		del := pc1[idx]
		del0 := del
		direction := del >> 31
		del += top + sum1

		value := (del << chanShift) >> chanShift
		out[idx] = value
		p0, p1, p2, p3, p4, p5 = p1, p2, p3, p4, p5, value

		if del0 != 0 {
			sgn := (signOfInt(diff4) ^ direction) - direction
			coef4 -= sgn
			del0 -= 1 * ((sgn * diff4) >> denShift)
			if del0^direction <= direction {
				goto store5
			}
			sgn = (signOfInt(diff3) ^ direction) - direction
			coef3 -= sgn
			del0 -= 2 * ((sgn * diff3) >> denShift)
			if del0^direction <= direction {
				goto store5
			}
			sgn = (signOfInt(diff2) ^ direction) - direction
			coef2 -= sgn
			del0 -= 3 * ((sgn * diff2) >> denShift)
			if del0^direction <= direction {
				goto store5
			}
			sgn = (signOfInt(diff1) ^ direction) - direction
			coef1 -= sgn
			del0 -= 4 * ((sgn * diff1) >> denShift)
			if del0^direction <= direction {
				goto store5
			}
			sgn = (signOfInt(diff0) ^ direction) - direction
			coef0 -= sgn
		}

	store5:
	}

	coefs[0] = int16(coef0) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[1] = int16(coef1) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[2] = int16(coef2) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[3] = int16(coef3) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[4] = int16(coef4) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
}

// unpcBlock6 is the optimized predictor for numActive == 6.
//
//nolint:gocognit // unpc_block's unrolled numActive == 6 path (dp_dec.c): the adaptive predictor's own branching
func unpcBlock6(pc1, out []int32, num int, coefs []int16, chanShift, denShift uint32, denHalf int32) {
	const lim = 7 // numActive(6) + 1

	// BCE: reslice to exact length so compiler knows bounds for forward and backward indexing.
	_ = coefs[5]
	pc1 = pc1[:num:num]
	out = out[:num:num]

	coef0 := int32(coefs[0])
	coef1 := int32(coefs[1])
	coef2 := int32(coefs[2])
	coef3 := int32(coefs[3])
	coef4 := int32(coefs[4])
	coef5 := int32(coefs[5])

	if num <= lim {
		return
	}
	p0, p1, p2, p3, p4, p5, p6 := out[0], out[1], out[2], out[3], out[4], out[5], out[6]
	for idx := lim; idx < num; idx++ {
		top := p0

		diff0 := top - p6
		diff1 := top - p5
		diff2 := top - p4
		diff3 := top - p3
		diff4 := top - p2
		diff5 := top - p1

		sum1 := (denHalf - coef0*diff0 - coef1*diff1 - coef2*diff2 - coef3*diff3 - coef4*diff4 - coef5*diff5) >> denShift

		del := pc1[idx]
		del0 := del
		direction := del >> 31
		del += top + sum1

		value := (del << chanShift) >> chanShift
		out[idx] = value
		p0, p1, p2, p3, p4, p5, p6 = p1, p2, p3, p4, p5, p6, value

		if del0 != 0 {
			sgn := (signOfInt(diff5) ^ direction) - direction
			coef5 -= sgn
			del0 -= 1 * ((sgn * diff5) >> denShift)
			if del0^direction <= direction {
				goto store6
			}
			sgn = (signOfInt(diff4) ^ direction) - direction
			coef4 -= sgn
			del0 -= 2 * ((sgn * diff4) >> denShift)
			if del0^direction <= direction {
				goto store6
			}
			sgn = (signOfInt(diff3) ^ direction) - direction
			coef3 -= sgn
			del0 -= 3 * ((sgn * diff3) >> denShift)
			if del0^direction <= direction {
				goto store6
			}
			sgn = (signOfInt(diff2) ^ direction) - direction
			coef2 -= sgn
			del0 -= 4 * ((sgn * diff2) >> denShift)
			if del0^direction <= direction {
				goto store6
			}
			sgn = (signOfInt(diff1) ^ direction) - direction
			coef1 -= sgn
			del0 -= 5 * ((sgn * diff1) >> denShift)
			if del0^direction <= direction {
				goto store6
			}
			sgn = (signOfInt(diff0) ^ direction) - direction
			coef0 -= sgn
		}

	store6:
	}

	coefs[0] = int16(coef0) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[1] = int16(coef1) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[2] = int16(coef2) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[3] = int16(coef3) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[4] = int16(coef4) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[5] = int16(coef5) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
}

// unpcBlock8 is the optimized predictor for numActive == 8.
//
//nolint:gocognit // unpc_block's unrolled numActive == 8 path (dp_dec.c): the adaptive predictor's own branching
func unpcBlock8(pc1, out []int32, num int, coefs []int16, chanShift, denShift uint32, denHalf int32) {
	const lim = 9 // numActive(8) + 1

	// BCE: reslice to exact length so compiler knows bounds for forward and backward indexing.
	_ = coefs[7]
	pc1 = pc1[:num:num]
	out = out[:num:num]

	coef0 := int32(coefs[0])
	coef1 := int32(coefs[1])
	coef2 := int32(coefs[2])
	coef3 := int32(coefs[3])
	coef4 := int32(coefs[4])
	coef5 := int32(coefs[5])
	coef6 := int32(coefs[6])
	coef7 := int32(coefs[7])

	if num <= lim {
		return
	}
	p0, p1, p2, p3, p4, p5, p6, p7, p8 := out[0], out[1], out[2], out[3], out[4], out[5], out[6], out[7], out[8]
	for idx := lim; idx < num; idx++ {
		top := p0

		diff0 := top - p8
		diff1 := top - p7
		diff2 := top - p6
		diff3 := top - p5
		diff4 := top - p4
		diff5 := top - p3
		diff6 := top - p2
		diff7 := top - p1

		sum1 := (denHalf - coef0*diff0 - coef1*diff1 - coef2*diff2 - coef3*diff3 - coef4*diff4 - coef5*diff5 - coef6*diff6 - coef7*diff7) >> denShift

		del := pc1[idx]
		del0 := del
		direction := del >> 31
		del += top + sum1

		value := (del << chanShift) >> chanShift
		out[idx] = value
		p0, p1, p2, p3, p4, p5, p6, p7, p8 = p1, p2, p3, p4, p5, p6, p7, p8, value

		if del0 != 0 {
			sgn := (signOfInt(diff7) ^ direction) - direction
			coef7 -= sgn
			del0 -= 1 * ((sgn * diff7) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff6) ^ direction) - direction
			coef6 -= sgn
			del0 -= 2 * ((sgn * diff6) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff5) ^ direction) - direction
			coef5 -= sgn
			del0 -= 3 * ((sgn * diff5) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff4) ^ direction) - direction
			coef4 -= sgn
			del0 -= 4 * ((sgn * diff4) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff3) ^ direction) - direction
			coef3 -= sgn
			del0 -= 5 * ((sgn * diff3) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff2) ^ direction) - direction
			coef2 -= sgn
			del0 -= 6 * ((sgn * diff2) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff1) ^ direction) - direction
			coef1 -= sgn
			del0 -= 7 * ((sgn * diff1) >> denShift)
			if del0^direction <= direction {
				goto store8
			}
			sgn = (signOfInt(diff0) ^ direction) - direction
			coef0 -= sgn
		}

	store8:
	}

	coefs[0] = int16(coef0) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[1] = int16(coef1) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[2] = int16(coef2) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[3] = int16(coef3) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[4] = int16(coef4) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[5] = int16(coef5) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[6] = int16(coef6) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
	coefs[7] = int16(coef7) // #nosec G115 -- the 16-bit field decodeSCECompressed read, +-1 a sample; unread after
}

// unpcBlockGeneral is the general predictor for any numActive.
//
//nolint:gocognit // unpc_block's general path (dp_dec.c): the adaptive predictor's own branching
func unpcBlockGeneral(
	pc1, out []int32,
	num int,
	coefs []int16,
	numActive int32,
	lim int,
	chanShift, denShift uint32,
	denHalf int32,
) {
	activeCount := int(numActive)
	coefsNA := coefs[:activeCount:activeCount] // BCE: compiler knows len and cap

	// BCE: reslice to exact length so compiler knows bounds.
	pc1 = pc1[:num:num]
	out = out[:num:num]

	for idx := lim; idx < num; idx++ {
		// Sub-slice the history window [idx-lim .. idx-1] for bounds check elimination.
		// hist[0] = out[idx-lim] = top, hist[activeCount] = out[idx-1] (since lim = activeCount+1).
		hist := out[idx-lim : idx : idx] // length = lim = activeCount+1; cap=idx for BCE

		top := hist[0]

		// Prediction sum: dot product of coefs and (history - top).
		var sum1 int32

		for k := range activeCount {
			sum1 += int32(coefsNA[k]) * (hist[activeCount-k] - top)
		}

		del := pc1[idx]
		del0 := del
		sign := signOfInt(del)
		del += top + ((sum1 + denHalf) >> denShift)
		out[idx] = (del << chanShift) >> chanShift

		// Coefficient adaptation.
		if sign > 0 {
			for k := activeCount - 1; k >= 0; k-- {
				dd := top - hist[activeCount-k]
				sgn := signOfInt(dd)
				coefsNA[k] -= int16(sgn) // #nosec G115 -- sgn is -1, 0 or 1 (signOfInt)
				// #nosec G115 -- activeCount is the 5-bit numU field and denShift the 4-bit one (decodeSCECompressed)
				del0 -= int32(activeCount-k) * ((sgn * dd) >> int32(denShift))
				if del0 <= 0 {
					break
				}
			}
		} else if sign < 0 {
			for k := activeCount - 1; k >= 0; k-- {
				dd := top - hist[activeCount-k]
				sgn := signOfInt(dd)
				coefsNA[k] += int16(sgn) // #nosec G115 -- sgn is -1, 0 or 1 (signOfInt)
				// #nosec G115 -- activeCount is the 5-bit numU field and denShift the 4-bit one (decodeSCECompressed)
				del0 -= int32(activeCount-k) * ((-sgn * dd) >> int32(denShift))
				if del0 >= 0 {
					break
				}
			}
		}
	}
}
