package wavpack

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// WavPack stores low bits first, including the low portion of truncated binary
// codes. An overread is sticky so a partial block can never be published.
type wavPackBits struct {
	bytes     []byte
	word      uint64
	available int
	bad       bool
}

// Refill in 32-bit chunks so the usual reads just consume cached bits.
// Reads request at most 33 bits, leaving room for another chunk when needed.
func (b *wavPackBits) refill(n int) {
	for b.available < n && len(b.bytes) >= 4 {
		b.word |= uint64(binary.LittleEndian.Uint32(b.bytes)) << b.available
		b.available += 32
		b.bytes = b.bytes[4:]
	}
	for b.available < n && len(b.bytes) != 0 {
		b.word |= uint64(b.bytes[0]) << b.available
		b.available += 8
		b.bytes = b.bytes[1:]
	}
}

func (b *wavPackBits) read(n int) uint32 {
	if b.available < n {
		b.refill(n)
	}
	if b.bad || b.available < n {
		b.bad = true
		return 0
	}
	value := uint32(b.word) & (uint32(1)<<n - 1)
	b.word >>= n
	b.available -= n
	return value
}

func (b *wavPackBits) unary(limit int) int {
	if b.available <= limit {
		b.refill(limit + 1)
	}
	n := bits.TrailingZeros64(^b.word)
	if b.bad || n > limit || n >= b.available {
		b.bad = true
		return 0
	}
	b.word >>= n + 1
	b.available -= n + 1
	return n
}

// extended is the length code for both zero runs and large unary magnitudes.
func (b *wavPackBits) extended() uint32 {
	n := b.unary(32)
	if n < 2 {
		return uint32(n)
	}
	return 1<<(n-1) | b.read(n-1)
}

func (b *wavPackBits) bounded(maximum uint32) uint32 {
	if maximum < 2 {
		return b.read(int(maximum))
	}
	width := bits.Len32(maximum)
	short := uint32(1<<width) - (maximum + 1)
	prefix := b.read(width - 1)
	if prefix < short {
		return prefix
	}
	return 2*prefix - short + b.read(1)
}

// The fractional tables define the codec's 8-bit logarithm. Generate them
// from the rounded log2 and exp2 functions so the wire arithmetic stays exact.
var wavPackLog, wavPackExp = func() ([256]uint32, [256]uint32) {
	var logarithm, exponent [256]uint32
	for i := range logarithm {
		x := float64(i) / 256
		logarithm[i] = uint32(math.Round(256 * math.Log2(1+x)))
		exponent[i] = uint32(math.Round(256 * math.Exp2(x)))
	}
	return logarithm, exponent
}()

func wavPackExpand(log int32) int32 {
	if log < 0 {
		return -wavPackExpand(-log)
	}
	base := wavPackExp[log&255]
	power := log >> 8
	if power <= 9 {
		return int32(base >> (9 - power))
	}
	return int32(base << ((power - 9) & 31))
}

func wavPackContract(value uint32) uint32 {
	value += value >> 9
	width := bits.Len32(value)
	if width < 9 {
		value <<= 9 - width
	} else {
		value >>= width - 9
	}
	return uint32(width)*256 + wavPackLog[value&255]
}

func wavPackSignedLog(data []byte) int32 {
	return wavPackExpand(int32(int16(binary.LittleEndian.Uint16(data))))
}

type wavPackEntropyChannel struct {
	median [3]uint32
	level  uint32
	limit  uint32
	acc    uint32
	step   int32
}

type wavPackEntropy struct {
	main       wavPackBits
	correction wavPackBits
	channel    [2]wavPackEntropyChannel
	flags      uint32
	width      int
	run        uint32
	carry      bool
	omit       bool
}

func (e *wavPackEntropy) init(medians, profile []byte) error {
	if len(medians) != 6*e.width {
		return wavPackInvalid("invalid entropy medians")
	}
	for i := range e.width {
		for j := range e.channel[i].median {
			e.channel[i].median[j] = uint32(wavPackExpand(int32(binary.LittleEndian.Uint16(medians))))
			medians = medians[2:]
		}
	}
	if e.flags&wvHybrid == 0 {
		return nil
	}

	hasLevel := e.flags&wvHybridBitrate != 0
	required := e.width * 2
	if hasLevel {
		required += e.width * 2
	}
	if len(profile) != required && len(profile) != required+e.width*2 {
		return wavPackInvalid("invalid hybrid profile")
	}
	if hasLevel {
		for i := range e.width {
			e.channel[i].level = uint32(wavPackExpand(int32(binary.LittleEndian.Uint16(profile))))
			profile = profile[2:]
		}
	}
	for i := range e.width {
		e.channel[i].acc = uint32(binary.LittleEndian.Uint16(profile)) << 16
		profile = profile[2:]
	}
	for i := 0; len(profile) != 0; i++ {
		e.channel[i].step = wavPackSignedLog(profile)
		profile = profile[2:]
	}
	return nil
}

func (e *wavPackEntropy) updateLimits() {
	var rate, level [2]int32
	for i := range e.width {
		c := &e.channel[i]
		c.acc += uint32(c.step)
		rate[i], level[i] = int32(c.acc>>16), int32((c.level+128)>>8)
	}
	if e.flags&wvHybridBitrate == 0 {
		for i := range e.width {
			e.channel[i].limit = uint32(wavPackExpand(rate[i]))
		}
		return
	}
	if e.width == 2 && e.flags&wvHybridBalance != 0 {
		balance := (level[1] - level[0] + rate[1] + 1) >> 1
		balance = min(max(balance, -rate[0]), rate[0])
		rate[0], rate[1] = rate[0]-balance, rate[0]+balance
	}
	for i := range e.width {
		log := max(level[i]-rate[i]+256, 0)
		e.channel[i].limit = uint32(wavPackExpand(log))
	}
}

func (c *wavPackEntropyChannel) interval(zone uint32) (uint32, uint32) {
	var start, width uint32
	for i := range c.median {
		value := &c.median[i]
		width = (*value >> 4) + 1
		scale := uint32(128 >> i)
		if zone == uint32(i) {
			*value -= 2 * ((*value + scale - 2) / scale)
			break
		}
		*value += 5 * ((*value + scale) / scale)
		if i == 2 {
			start += (zone - 2) * width
		} else {
			start += width
		}
	}
	const mask = 1<<31 - 1
	return start & mask, max(start&mask, (start+width-1)&mask)
}

func (e *wavPackEntropy) residual(ch int) (lossy, correction int32) {
	c := &e.channel[ch]
	if !e.omit && !e.carry && (e.channel[0].median[0]|e.channel[1].median[0]) < 2 {
		if e.run != 0 {
			e.run--
		} else if e.run = e.main.extended(); e.run != 0 {
			e.channel[0].median, e.channel[1].median = [3]uint32{}, [3]uint32{}
		}
		if e.run != 0 {
			c.level -= (c.level + 128) >> 8
			return 0, 0
		}
	}

	var zone uint32
	if e.omit {
		e.omit = false
	} else {
		zone = uint32(e.main.unary(16))
		if zone == 16 {
			extension := e.main.extended()
			if extension > math.MaxUint32-16 {
				e.main.bad = true
			}
			zone += extension
		}
		nextCarry := zone&1 != 0
		zone >>= 1
		if e.carry {
			zone++
		}
		e.carry, e.omit = nextCarry, !nextCarry
	}

	if ch == 0 && e.flags&wvHybrid != 0 {
		e.updateLimits()
	}
	low, high := c.interval(zone)
	magnitude := low
	if c.limit == 0 {
		magnitude += e.main.bounded(high - low)
	} else {
		for high-low > c.limit {
			mid := low + (high-low+1)/2
			if e.main.read(1) != 0 {
				low = mid
			} else {
				high = mid - 1
			}
		}
		magnitude = low + (high-low+1)/2
	}
	negative := e.main.read(1) != 0
	lossy = int32(magnitude)
	if c.limit != 0 && e.correction.bytes != nil {
		correction = int32(low + e.correction.bounded(high-low) - magnitude)
	}
	if e.flags&wvHybridBitrate != 0 {
		c.level += wavPackContract(magnitude) - ((c.level + 128) >> 8)
	}
	if negative {
		return ^lossy, -correction
	}
	return lossy, correction
}
