package flac

import (
	"encoding/binary"
	"math/bits"
)

const riceLookupBits = 12

// Short Rice words can be decoded in one lookup. A packed entry holds up
// to four signed 5-bit values, the number of bits consumed, and the sample count.
var shortRiceWords = func() [2][1 << riceLookupBits]uint32 {
	var table [2][1 << riceLookupBits]uint32
	for parameter := range table {
		mask := uint64(1<<parameter) - 1
		for prefix := range table[parameter] {
			word := uint64(prefix) << (64 - riceLookupBits)
			var width, count uint
			var entry uint32
			for count < 4 {
				q := uint(bits.LeadingZeros64(word))
				step := q + 1 + uint(parameter)
				if width+step > riceLookupBits {
					break
				}
				folded := uint64(q)<<parameter | (word>>(64-step))&mask
				value := int64(folded>>1) ^ -int64(folded&1)
				entry |= (uint32(value) & 31) << (5 * count)
				word <<= step
				width += step
				count++
			}
			// At least two symbols fit in 12 bits, so each decoded
			// value of a k=0 or k=1 entry fits in five signed bits.
			if count >= 2 {
				table[parameter][prefix] = entry | uint32(width)<<20 | uint32(count)<<24
			}
		}
	}
	return table
}()

func readSubframeRice[T frameSample](br *Reader, samples []T, parameter uint) (bool, error) {
	if parameter < uint(len(shortRiceWords)) && len(samples) >= 16 {
		return readShortRice(br, samples, parameter)
	}
	return readSubframeRiceScalar(br, samples, parameter)
}

func readShortRice[T frameSample](br *Reader, samples []T, parameter uint) (bool, error) {
	table := &shortRiceWords[parameter]
	word, available := br.word, br.bits
	next, input := br.next, br.input[:br.end]
	valid := true
	for len(samples) >= 4 {
		if available < riceLookupBits {
			// A refill overlaps the current word so the lookup can
			// see a group of short residuals across a word boundary.
			start := next - int((available+7)/8)
			if len(input)-start >= 8 {
				skip := -available & 7
				word = binary.BigEndian.Uint64(input[start:]) << skip
				available, next = 64-skip, start+8
			}
		}
		if available >= riceLookupBits {
			entry := table[word>>(64-riceLookupBits)]
			if entry != 0 {
				samples[0], samples[1] = T(int32(entry<<27)>>27), T(int32(entry<<22)>>27)
				samples[2], samples[3] = T(int32(entry<<17)>>27), T(int32(entry<<12)>>27)
				width := uint(entry>>20) & 15
				word <<= width
				available -= width
				samples = samples[int(entry>>24):]
				continue
			}
		}

		// Near the end of the buffer or for a long unary code, the
		// scalar path consumes one residual and checks any refills.
		br.word, br.bits, br.next = word, available, next
		ok, err := readSubframeRiceScalar(br, samples[:1], parameter)
		if err != nil {
			return false, err
		}
		word, available = br.word, br.bits
		next, input = br.next, br.input[:br.end]
		valid = valid && ok
		samples = samples[1:]
	}
	br.word, br.bits, br.next = word, available, next
	ok, err := readSubframeRiceScalar(br, samples, parameter)
	return valid && ok, err
}
