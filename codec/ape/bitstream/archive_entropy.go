package bitstream

import (
	"context"
	"math"
	"math/bits"
)

// readAPEArchiveBits consumes bits within the logical byte order used by
// apeBytes. Before version 3.81, even a frame header may start between bytes.
func readAPEArchiveBits(input *apeBytes, bitOffset *int, width uint) uint32 {
	var value uint32
	for width != 0 && input.err == nil {
		octet := input.peek()
		remaining := uint(8 - *bitOffset)
		take := min(remaining, width)
		part := octet >> (remaining - take) & (1<<take - 1)
		value = value<<take | uint32(part)
		advanceAPEArchiveBits(input, bitOffset, int(take))
		width -= take
	}
	return value
}

func advanceAPEArchiveBits(input *apeBytes, offset *int, count int) {
	next := *offset + count
	input.pos += next / 8
	*offset = next % 8
}

func apeArchiveImplicitZero(version int) bool {
	return version > 3890 && version < apeArchiveRangeVersion
}

// The older encoder completes one residual plane before starting the next.
// Rice-coded planes share the current bit offset. Range-coded planes each
// start a fresh byte-oriented coder.
func decodeAPEArchiveResiduals(ctx context.Context, h apeHeader, input *apeBytes, bitOffset int, x, y []int32) error {
	if h.version >= apeArchiveRangeVersion {
		return decodeAPEArchiveRange(ctx, h.version, input, bitOffset, x, y)
	}
	if apeArchiveImplicitZero(h.version) {
		// These markers leave the residual planes empty in the vendor
		// decoder. Their frames still have to pass the PCM checksum.
		clear(x)
		clear(y)
		return ctx.Err()
	}

	for _, plane := range [2][]int32{x, y} {
		if len(plane) == 0 {
			continue
		}
		var err error
		if h.level == 3 && h.version < 3800 {
			err = decodeAPEArchiveExtraWindow(ctx, h.version, input, &bitOffset, plane)
		} else if h.version < 3860 {
			err = decodeAPEArchiveWindow(ctx, input, &bitOffset, plane)
		} else {
			err = decodeAPEArchiveRice(ctx, h.version, input, &bitOffset, plane)
		}
		if err != nil {
			return err
		}
	}
	return input.err
}

func decodeAPEArchiveRange(ctx context.Context, version int, input *apeBytes, bitOffset int, x, y []int32) error {
	if bitOffset != 0 {
		return errAPEFrame
	}
	coder := startAPERange(input)
	if err := decodeAPEArchiveRangePlane(ctx, version, &coder, x); err != nil {
		return err
	}
	if len(y) == 0 {
		return nil
	}

	// The range decoder reads ahead during normalization. The next
	// plane's byte prefix starts two bytes before that normalized cursor.
	coder.scale(1)
	if input.err != nil {
		return input.err
	}
	input.pos -= 2
	coder = startAPERange(input)
	return decodeAPEArchiveRangePlane(ctx, version, &coder, y)
}

func decodeAPEArchiveRangePlane(ctx context.Context, version int, coder *apeRange, plane []int32) error {
	state := apeEntropy{average: 16384, bits: 10}
	for i := range plane {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		if version >= 3910 {
			plane[i] = int32(coder.legacyResidual(&state))
		} else {
			plane[i] = apeArchiveRange3900(coder, &state)
		}
		if coder.input.err != nil {
			return coder.input.err
		}
	}
	return nil
}

// Version 3.90 reads a wide remainder as one interval. Starting in 3.91,
// the same value is coded in two intervals when it exceeds 16 bits.
func apeArchiveRange3900(coder *apeRange, state *apeEntropy) int32 {
	quotient := coder.overflow(apeLegacyOverflowCDF[:])
	width := uint(0)
	if state.bits != 0 {
		width = state.bits - 1
	}
	if quotient == 63 {
		width = uint(coder.digits(1 << 5))
		quotient = 0
	}
	coder.scale(1)
	if coder.width < 1<<width {
		if coder.input.err == nil {
			coder.input.err = errAPEFrame
		}
		return 0
	}
	folded := uint64(quotient)<<width | uint64(coder.digits(1<<width))
	if folded > math.MaxUint32 {
		coder.input.err = errAPEFrame
		return 0
	}

	value := state.unfold(folded)
	if state.bits != 0 && state.average < 1<<(state.bits+4) {
		state.bits--
	} else if state.bits < 27 && state.average >= 1<<(state.bits+5) {
		state.bits++
	}
	return int32(value)
}

// The first five values prime the rolling Rice model with width 10. After
// priming, the width follows the mean of at most 64 earlier folded values.
func decodeAPEArchiveWindow(ctx context.Context, input *apeBytes, offset *int, plane []int32) error {
	var history [64]uint64
	var sum uint64
	for i := range plane {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		width := uint(10)
		if i >= 5 {
			average := sum / uint64(min(i, len(history)))
			width = uint(max(bits.Len64(average)-1, 0))
		}
		quotient := apeArchiveUnary(input, offset)
		value, err := apeArchiveRiceValue(input, offset, quotient, width)
		if err != nil {
			return err
		}
		slot := i % len(history)
		sum = sum - history[slot] + value
		history[slot] = value
		plane[i] = unfoldAPEArchiveRice(value)
	}
	return nil
}

func decodeAPEArchiveRice(ctx context.Context, version int, input *apeBytes, offset *int, plane []int32) error {
	width, running := uint(10), uint64(16384)
	for i := range plane {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		quotient := apeArchiveUnary(input, offset)
		if version > 3880 {
			// A group of 16 zeroes extends the remainder by four bits.
			width += 4 * (quotient / 16)
			quotient %= 16
		}
		value, err := apeArchiveRiceValue(input, offset, quotient, width)
		if err != nil {
			return err
		}
		plane[i] = unfoldAPEArchiveRice(value)
		running = running - ((running + 8) >> 4) + value
		if width != 0 && running < 1<<(width+4) {
			width--
		} else if width < 24 && running >= 1<<(width+5) {
			width++
		}
	}
	return nil
}

func apeArchiveUnary(input *apeBytes, bitOffset *int) uint {
	var count uint
	for input.err == nil {
		octet := input.peek()
		remaining := 8 - *bitOffset
		zeros := bits.LeadingZeros8(uint8(octet << *bitOffset))
		if zeros < remaining {
			advanceAPEArchiveBits(input, bitOffset, zeros+1)
			return count + uint(zeros)
		}
		count += uint(remaining)
		advanceAPEArchiveBits(input, bitOffset, remaining)
	}
	return 0
}

func apeArchiveRiceValue(input *apeBytes, bitOffset *int, quotient, width uint) (uint64, error) {
	if input.err != nil {
		return 0, input.err
	}
	if width > 31 || uint64(quotient) > uint64(math.MaxUint32)>>width {
		return 0, errAPEFrame
	}
	value := uint64(quotient)<<width | uint64(readAPEArchiveBits(input, bitOffset, width))
	return value, input.err
}

func unfoldAPEArchiveRice(value uint64) int32 {
	magnitude := int32(value >> 1)
	if value&1 != 0 {
		return magnitude + 1
	}
	return -magnitude
}

// Early Extra High prefixes each plane with pairs of delays. The decoder
// undoes their effects after Rice decoding, from the last pair to the first.
func decodeAPEArchiveExtraWindow(ctx context.Context, version int, input *apeBytes, bitOffset *int, plane []int32) error {
	countBits, lagBits, warmup := uint(3), uint(5), 32
	adaptive := version >= apeArchiveEarlyPredictorVersion
	switch {
	case version >= 3600:
		lagBits = 6
	case !adaptive:
		countBits, lagBits, warmup = 4, 6, 64
	}
	var pairs [16]struct{ add, subtract int }
	count := int(readAPEArchiveBits(input, bitOffset, countBits)) + 1
	for i := range count {
		pairs[i].add = int(readAPEArchiveBits(input, bitOffset, lagBits))
		pairs[i].subtract = int(readAPEArchiveBits(input, bitOffset, lagBits))
	}
	if err := decodeAPEArchiveWindow(ctx, input, bitOffset, plane); err != nil {
		return err
	}
	for i := count - 1; i >= 0; i-- {
		pair := pairs[i]
		if version >= 3600 {
			if err := filterAPEArchiveExtraPair(ctx, plane, pair.add, pair.subtract); err != nil {
				return err
			}
			continue
		}
		if err := filterAPEArchiveExtraOffset(ctx, plane, pair.subtract, warmup, -1, adaptive); err != nil {
			return err
		}
		if err := filterAPEArchiveExtraOffset(ctx, plane, pair.add, warmup, 1, adaptive); err != nil {
			return err
		}
	}
	return nil
}
