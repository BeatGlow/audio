package flac

import (
	"math"
	"math/bits"

	"github.com/icza/bitio"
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
	for order := range min(len(samples), len(fixedCoeffs)) {
		folded := candidate[:len(samples)-order]
		total, ok := foldFixedResiduals(folded, samples, order)
		if !ok {
			continue
		}
		parameter, cost := chooseRiceParameter(folded, total)
		cost += uint64(order * depth) // Warm-up samples.
		if cost < bitLimit {
			bitLimit = cost
			best = fixedSubframe{folded: folded, order: uint8(order), parameter: parameter}
			candidate, saved = saved, candidate
		}
	}
	return best
}

func foldFixedResiduals(dst []uint32, samples []int32, order int) (uint64, bool) {
	coeffs := fixedCoeffs[order]
	var total uint64
	for i := range dst {
		n := i + order
		residual := int64(samples[n])
		for j, coeff := range coeffs {
			residual -= coeff * int64(samples[n-1-j])
		}
		// FLAC excludes -2^31 from its signed residual range.
		if residual <= math.MinInt32 || residual > math.MaxInt32 {
			return 0, false
		}
		folded := uint32(residual<<1 ^ residual>>63)
		dst[i] = folded
		total += uint64(folded)
	}
	return total, true
}

func chooseRiceParameter(folded []uint32, total uint64) (uint8, uint64) {
	count := uint64(len(folded))
	// The mean estimates the split between the unary and binary parts.
	// Compare the exact bit costs near the estimate, including header bits.
	guess := bits.Len64(total/count) - 1
	start, end := max(0, guess-1), min(escape5-1, guess+1)
	bestCost := uint64(math.MaxUint64)
	var best uint8
	for k := start; k <= end; k++ {
		parameter := uint8(k)
		_, paramBits := riceMethod(parameter)
		cost := uint64(6+paramBits) + count*uint64(k+1)
		for _, residual := range folded {
			cost += uint64(residual >> k)
		}
		if cost < bestCost {
			best, bestCost = parameter, cost
		}
	}
	return best, bestCost
}

func riceMethod(parameter uint8) (method uint64, paramBits uint8) {
	if parameter < escape4 {
		return method4bit, 4
	}
	return method5bit, 5
}

func (s fixedSubframe) write(wire *bitio.Writer, samples []int32, depth uint8) {
	wire.TryWriteByte((8 + s.order) << 1)
	writeRawSamples(wire, samples[:s.order], depth)
	method, paramBits := riceMethod(s.parameter)
	wire.TryWriteBits(method, 2)
	wire.TryWriteBits(0, 4) // One partition for the whole residual.
	wire.TryWriteBits(uint64(s.parameter), paramBits)
	for _, residual := range s.folded {
		quotient := residual >> s.parameter
		for quotient >= 64 {
			wire.TryWriteBits(0, 64)
			quotient -= 64
		}
		wire.TryWriteBits(1, uint8(quotient)+1)
		wire.TryWriteBits(uint64(residual), s.parameter)
	}
}

func writeRawSamples(wire *bitio.Writer, samples []int32, depth uint8) {
	for _, sample := range samples {
		wire.TryWriteBits(uint64(uint32(sample)), depth)
	}
}
