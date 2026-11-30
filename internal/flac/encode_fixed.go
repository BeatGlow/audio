package flac

import (
	"math"
	"math/bits"
)

const (
	maxFixedOrder = 4
	riceMethod4   = 0
	riceMethod5   = 1
	riceEscape4   = 15
	riceEscape5   = 31
)

type fixedSubframe struct {
	folded    []uint32
	order     uint8
	parameter uint8
}

func chooseFixedSubframe(samples []int32, depth int, scratch []uint32) fixedSubframe {
	// Preserve the winning residuals as we evaluate the other orders.
	candidate, saved := scratch[:len(samples)], scratch[len(samples):]
	var best fixedSubframe
	bitLimit := uint64(len(samples) * depth) // Verbatim payload size.
	for order := range min(len(samples), maxFixedOrder+1) {
		warmup := uint64(order * depth)
		if warmup >= bitLimit {
			break
		}
		folded := candidate[:len(samples)-order]
		total, ok := foldFixedResiduals(folded, samples, order)
		if !ok {
			continue
		}
		parameter, cost := chooseRiceParameter(folded, total, bitLimit-warmup)
		if cost < bitLimit-warmup {
			bitLimit = cost + warmup
			best = fixedSubframe{folded: folded, order: uint8(order), parameter: parameter}
			candidate, saved = saved, candidate
		}
	}
	return best
}

func foldFixedResiduals(dst []uint32, samples []int32, order int) (uint64, bool) {
	var total uint64
	for i, sample := range samples[order:] {
		residual := int64(sample)
		if order != 0 {
			// The fixed predictors are the first four differences. Their
			// known coefficients avoid a multiply-and-accumulate loop.
			history := samples[i : i+order]
			switch order {
			case 1:
				residual -= int64(history[0])
			case 2:
				_ = history[1]
				residual -= 2*int64(history[1]) - int64(history[0])
			case 3:
				_ = history[2]
				residual -= 3*(int64(history[2])-int64(history[1])) + int64(history[0])
			case 4:
				_ = history[3]
				residual -= 4*(int64(history[3])+int64(history[1])) - 6*int64(history[2]) - int64(history[0])
			}
		}
		// FLAC excludes -2^31 from its signed residual range.
		if uint64(residual+math.MaxInt32) > 2*math.MaxInt32 {
			return 0, false
		}
		folded := uint32(residual<<1 ^ residual>>63)
		dst[i] = folded
		total += uint64(folded)
	}
	return total, true
}

func chooseRiceParameter(folded []uint32, total, limit uint64) (uint8, uint64) {
	count := uint64(len(folded))
	// The mean estimates the split between the unary and binary parts.
	// Compare the exact bit costs near the estimate, including header bits.
	guess := bits.Len64(total/count) - 1
	start, end := max(0, guess-1), min(riceEscape5-1, guess+1)
	// Shifting the sum instead of each residual overestimates the sum of
	// the quotients by at most len(folded)-1. Skip the scan if even this
	// lower cost bound cannot improve on the chosen subframe.
	canImprove := false
	for k := start; k <= end; k++ {
		_, paramBits := riceMethod(uint8(k))
		quotient := max(total>>k, count-1) - (count - 1)
		lower := uint64(6+paramBits) + count*uint64(k+1) + quotient
		if lower < limit {
			canImprove = true
			break
		}
	}
	if !canImprove {
		return 0, limit
	}
	// Every candidate is within two bits of the smallest parameter. Shift
	// each residual once by that parameter to count all three unary lengths
	// in one pass.
	var low, middle, high uint64
	for _, residual := range folded {
		quotient := uint64(residual >> (uint(start) & 31))
		low += quotient
		middle += quotient >> 1
		high += quotient >> 2
	}
	quotientCosts := [3]uint64{low, middle, high}
	bestCost := uint64(math.MaxUint64)
	var best uint8
	for k := start; k <= end; k++ {
		parameter := uint8(k)
		_, paramBits := riceMethod(parameter)
		cost := uint64(6+paramBits) + count*uint64(k+1) + quotientCosts[k-start]
		if cost < bestCost {
			best, bestCost = parameter, cost
		}
	}
	return best, bestCost
}

func riceMethod(parameter uint8) (method uint64, paramBits uint8) {
	if parameter < riceEscape4 {
		return riceMethod4, 4
	}
	return riceMethod5, 5
}

func (s fixedSubframe) write(wire *frameBitWriter, samples []int32, depth uint8) {
	wire.writeBits(uint64(8+s.order)<<1, 8)
	writeRawSamples(wire, samples[:s.order], depth)
	method, paramBits := riceMethod(s.parameter)
	wire.writeBits(method, 2)
	wire.writeBits(0, 4) // One partition for the whole residual.
	wire.writeBits(uint64(s.parameter), paramBits)
	marker := uint64(1) << s.parameter
	for _, residual := range s.folded {
		quotient := residual >> s.parameter
		for quotient >= 64 {
			wire.writeBits(0, 64)
			quotient -= 64
		}
		value := marker | uint64(residual)&(marker-1)
		width := uint8(quotient) + 1 + s.parameter
		if width > 64 {
			wire.writeBits(0, uint8(quotient))
			width = 1 + s.parameter
		}
		wire.writeBits(value, width)
	}
}
