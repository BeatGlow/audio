package flac

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
)

// readSubframe implements RFC 9639 section 9.2. The caller supplies the
// channel depth, including the extra bit for a stereo side channel.
func readSubframe[T frameSample](br *Reader, samples []T, depth int) error {
	subframeBits, err := br.ReadBits(8)
	if err != nil {
		return err
	}
	if subframeBits&0x80 != 0 {
		return fmt.Errorf("%w: nonzero subframe padding bit", ErrUnsupported)
	}
	var wasted uint
	if subframeBits&1 != 0 {
		wasted, err = readWastedDepth(br, uint(depth))
		if err != nil {
			return err
		}
	}
	width := uint(depth) - wasted
	kind := (subframeBits >> 1) & 0x3f
	switch {
	case kind == 0:
		sample, err := readSubframeSigned(br, width)
		if err != nil {
			return err
		}
		for i := range samples {
			samples[i] = T(sample << wasted)
		}
		return nil
	case kind == 1:
		err = readSubframeSamples(br, samples, width)
		if err == nil {
			shiftWasted(samples, wasted)
		}
		return err
	case kind >= 8 && kind <= 12:
		order := int(kind - 8)
		return readPredictedSubframe(br, samples, width, wasted, order, false)
	case kind >= 32:
		order := int(kind - 31)
		return readPredictedSubframe(br, samples, width, wasted, order, true)
	default:
		return fmt.Errorf("%w: reserved subframe type %d", ErrUnsupported, kind)
	}
}

// shiftWasted restores the wasted bits of RFC 9639 section 9.2.2.
func shiftWasted[T frameSample](samples []T, wasted uint) {
	if wasted == 0 {
		return
	}
	for i := range samples {
		samples[i] <<= wasted
	}
}

func readWastedDepth(br *Reader, depth uint) (uint, error) {
	for wasted := uint(1); wasted < depth; wasted++ {
		stop, err := br.ReadBits(1)
		if err != nil {
			return 0, err
		}
		if stop != 0 {
			return wasted, nil
		}
	}
	return 0, fmt.Errorf("%w: wasted bits exhaust subframe depth", ErrUnsupported)
}

func readSubframeSigned(br *Reader, width uint) (int64, error) {
	bits, err := br.ReadBits(width)
	if err != nil {
		return 0, err
	}
	shift := 64 - width
	return int64(bits<<shift) >> shift, nil
}

func readSubframeSamples[T frameSample](br *Reader, samples []T, width uint) error {
	if handled, err := readAlignedPCM(br, samples, width); handled {
		return err
	}
	for i := range samples {
		sample, err := readSubframeSigned(br, width)
		if err != nil {
			return err
		}
		samples[i] = T(sample)
	}
	return nil
}

// readPredictedSubframe reads a fixed or linear predictor subframe and
// restores both the samples and their wasted bits.
func readPredictedSubframe[T frameSample](br *Reader, samples []T, width, wasted uint, order int, linear bool) error {
	if order >= len(samples) {
		return fmt.Errorf("%w: predictor order %d in a block of %d samples", ErrUnsupported, order, len(samples))
	}
	if err := readSubframeSamples(br, samples[:order], width); err != nil {
		return err
	}
	var coefficients [32]int64
	var shift uint
	if linear {
		precision, err := br.ReadBits(4)
		if err != nil {
			return err
		}
		if precision == 15 {
			return fmt.Errorf("%w: reserved LPC coefficient precision", ErrUnsupported)
		}
		right, err := br.ReadBits(5)
		if err != nil {
			return err
		}
		if right >= 16 {
			return fmt.Errorf("%w: negative LPC prediction shift", ErrUnsupported)
		}
		shift = uint(right)
		if err := readSubframeSamples(br, coefficients[:order], uint(precision)+1); err != nil {
			return err
		}
	}

	if err := readSubframeResidual(br, samples, order); err != nil {
		return err
	}
	if !linear {
		return restoreFixedSubframe(samples, order, width, wasted)
	}
	return restoreSubframe(samples, coefficients[:order], shift, width, wasted)
}

// readSubframeResidual reads the complete residual before reporting a value
// outside the int32 range. The frame reader can still verify the frame CRC.
func readSubframeResidual[T frameSample](br *Reader, samples []T, warmup int) error {
	residualBits, err := br.ReadBits(6)
	if err != nil {
		return err
	}
	coding := residualBits >> 4
	if coding > 1 {
		return fmt.Errorf("%w: reserved residual coding method %d", ErrUnsupported, coding)
	}
	parameterBits := 4 + uint(coding)
	escape := uint64(1<<parameterBits) - 1
	partitions := 1 << (residualBits & 15)
	size := len(samples) / partitions
	if len(samples)%partitions != 0 || size <= warmup {
		return fmt.Errorf("%w: residual partition count %d for block %d and predictor %d", ErrUnsupported, partitions, len(samples), warmup)
	}

	outOfRange := false
	first := warmup
	for partition := 1; partition <= partitions; partition++ {
		last := partition * size
		dest := samples[first:last]
		first = last
		parameter, err := br.ReadBits(parameterBits)
		if err != nil {
			return err
		}
		if parameter == escape {
			width, err := br.ReadBits(5)
			if err != nil {
				return err
			}
			if width == 0 {
				clear(dest)
			} else if err := readSubframeSamples(br, dest, uint(width)); err != nil {
				return err
			}
			continue
		}
		valid, err := readSubframeRice(br, dest, uint(parameter))
		if err != nil {
			return err
		}
		outOfRange = outOfRange || !valid
	}
	if outOfRange {
		return ErrSampleOutOfRange
	}
	return nil
}

func readSubframeRiceScalar[T frameSample](br *Reader, samples []T, parameter uint) (bool, error) {
	// Accept the full signed int32 range for compatibility with existing
	// streams. A symbol that crosses the current word uses the same
	// checked refill path as any other bit read.
	// All Rice parameters fit in the five-bit field, excluding escape.
	parameter &= 31
	symbolBase := 1 + parameter
	limit := uint64(math.MaxUint32) >> parameter
	mask := uint64(1<<parameter) - 1
	word, available := br.word, br.bits
	next, input := br.next, br.input[:br.end]
	// limit is a run of low bits, so the OR of all quotients exceeds it
	// exactly when one of them does.
	var quotients uint64
	for i := range samples {
		zeros := uint(bits.LeadingZeros64(word))
		width := zeros + symbolBase
		if width > available && available <= 56 && len(input)-next >= 8 {
			// Fill the whole-byte space below the current bit window
			// without advancing into the next input refill.
			add := (64 - available) &^ 7
			incoming := binary.BigEndian.Uint64(input[next:])
			word |= (incoming >> available) & (^uint64(0) << ((64 - available) & 7))
			available += add
			next += int(add / 8)
			zeros = uint(bits.LeadingZeros64(word))
			width = zeros + symbolBase
		}
		quotient := uint64(zeros)
		var remainder uint64
		if width <= available && width < 64 {
			// One shift consumes a symbol of 1 to 63 bits and keeps
			// the shift off the critical path of the next symbol. A
			// symbol that fills the whole word takes the slow path.
			remainder = (word >> ((64 - width) & 63)) & mask
			word <<= width & 63
			available -= width
		} else {
			br.word, br.bits, br.next = word, available, next
			var err error
			quotient, err = br.ReadUnary()
			if err != nil {
				return false, err
			}
			remainder, err = br.ReadBits(parameter)
			if err != nil {
				return false, err
			}
			word, available = br.word, br.bits
			next, input = br.next, br.input[:br.end]
		}
		quotients |= quotient
		folded := quotient<<parameter | remainder
		samples[i] = T(int64(folded>>1) ^ -int64(folded&1))
	}
	br.word, br.bits, br.next = word, available, next
	return quotients <= limit, nil
}

//go:generate go run gen_lpc_order.go

func restoreSubframe[T frameSample](samples []T, coefficients []int64, shift, width, wasted uint) error {
	if handled, err := restoreLPCTranspose(samples, coefficients, shift, width); handled {
		if err == nil {
			shiftWasted(samples, wasted)
		}
		return err
	}
	if handled, err := restoreLPCOrder(samples, coefficients, shift, width, wasted); handled {
		return err
	}
	order := len(coefficients)
	// A chronological window keeps the samples in forward memory order.
	var reversed [32]int64
	for j, coefficient := range coefficients {
		reversed[order-1-j] = coefficient
	}
	taps := reversed[:order]
	limit := int64(1) << (width - 1)
	for i, residual := range samples[order:] {
		past := samples[i : i+order]
		var prediction int64
		for j, coefficient := range taps {
			prediction += coefficient * int64(past[j])
		}
		sample := int64(residual) + (prediction >> shift)
		// Check before the sample enters the next prediction. The sum fits
		// int64 with 33-bit samples, 15-bit coefficients, and at most 32 taps.
		if uint64(sample+limit) >= uint64(2*limit) {
			return ErrSampleOutOfRange
		}
		samples[i+order] = T(sample)
	}
	shiftWasted(samples, wasted)
	return nil
}

// restoreFixedSubframe integrates the order-th backward differences from
// RFC 9639 Table 20. Every lower difference belongs to the previous sample
// until updated, so one pass reconstructs the original sequence. The
// differences stay in locals, so each sample is stored with its wasted bits
// restored, and the warm-up samples are shifted last.
func restoreFixedSubframe[T frameSample](samples []T, order int, width, wasted uint) error {
	limit := int64(1) << (width - 1)
	span := uint64(2 * limit)
	residuals := samples[order:]
	switch order {
	case 0:
		for _, sample := range residuals {
			if uint64(int64(sample)+limit) >= span {
				return ErrSampleOutOfRange
			}
		}
		shiftWasted(residuals, wasted)
	case 1:
		sample := int64(samples[0])
		for i, residual := range residuals {
			sample += int64(residual)
			if uint64(sample+limit) >= span {
				return ErrSampleOutOfRange
			}
			residuals[i] = T(sample << wasted)
		}
	case 2:
		sample := int64(samples[1])
		first := sample - int64(samples[0])
		for i, residual := range residuals {
			first += int64(residual)
			sample += first
			if uint64(sample+limit) >= span {
				return ErrSampleOutOfRange
			}
			residuals[i] = T(sample << wasted)
		}
	case 3:
		sample := int64(samples[2])
		first := sample - int64(samples[1])
		second := first - (int64(samples[1]) - int64(samples[0]))
		for i, residual := range residuals {
			second += int64(residual)
			first += second
			sample += first
			if uint64(sample+limit) >= span {
				return ErrSampleOutOfRange
			}
			residuals[i] = T(sample << wasted)
		}
	case 4:
		sample := int64(samples[3])
		first := sample - int64(samples[2])
		previousFirst := int64(samples[2]) - int64(samples[1])
		second := first - previousFirst
		third := second - (previousFirst - (int64(samples[1]) - int64(samples[0])))
		for i, residual := range residuals {
			third += int64(residual)
			second += third
			first += second
			sample += first
			if uint64(sample+limit) >= span {
				return ErrSampleOutOfRange
			}
			residuals[i] = T(sample << wasted)
		}
	}
	shiftWasted(samples[:order], wasted)
	return nil
}
