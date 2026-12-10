package vorbis

import (
	"encoding/binary"
	"math/bits"
)

const (
	blockBits = 10
	blockSize = 1 << blockBits
	blockHop  = blockSize / 2

	residueSize  = 16 // Coefficients per residue partition.
	residueLimit = 256
	residueCodes = 2 * residueLimit
)

const (
	floorBook = iota
	classBook
	residueBook
)

// floorBins are ordered by frequency. Vorbis transmits the two endpoints
// first, followed by the interior posts in order of increasing frequency.
var floorBins = [...]int{0, 16, 32, 64, 128, 192, 256, 384, blockHop}

func identificationPacket(rate, channels int) []byte {
	packet := make([]byte, 30)
	copy(packet, "\x01vorbis")
	packet[11] = byte(channels)
	binary.LittleEndian.PutUint32(packet[12:], uint32(rate))
	packet[28] = blockBits<<4 | blockBits
	packet[29] = 1
	return packet
}

// setupPacket writes one fixed-size mode with a type 1 floor, type 1 residue,
// and one mapping for all channels. See Vorbis I sections 3, 4, 7, and 8.
func setupPacket() []byte {
	p := packetBits{data: []byte("\x05vorbis")}
	p.write(residueBook, 8) // codebook count minus one
	p.bookHeader(256)
	for range 256 {
		p.write(7, 5) // 8-bit floor post symbols
	}
	p.write(0, 4) // floor book has no value lookup
	p.bookHeader(2)
	p.write(0, 10) // two 1-bit residue class symbols
	p.write(0, 4)  // class book has no value lookup
	p.bookHeader(residueCodes)
	for _, code := range residueBookCodes {
		p.write(uint32(code.width-1), 5)
	}
	// With dimension one, lookup type 1 has one multiplicand per entry.
	// It expresses a scalar lookup while staying compatible with decoders
	// that implement lattice lookup only.
	p.write(1, 4)
	p.write(1<<31|788<<21|residueLimit, 32) // Vorbis float -256
	p.write(788<<21|1, 32)                  // Vorbis float 1
	p.write(8, 4)                           // nine bits per lookup value
	p.write(0, 1)                           // no accumulation between dimensions
	for symbol := range residueCodes {
		// Zigzag order gives the shortest codewords to small values.
		value := (symbol + 1) / 2
		if symbol&1 != 0 {
			value = -value
		}
		p.write(uint32(value+residueLimit), 9)
	}

	p.write(0, 6)  // one time configuration
	p.write(0, 16) // placeholder transform type

	p.write(0, 6)  // one floor configuration
	p.write(1, 16) // floor type 1
	p.write(uint32(len(floorBins)-2), 5)
	for range floorBins[1 : len(floorBins)-1] {
		p.write(0, 4) // class zero
	}
	p.write(0, 3) // one post per class
	p.write(0, 2) // no subclass selection
	p.write(floorBook+1, 8)
	p.write(0, 2) // amplitude multiplier 1
	p.write(blockBits-1, 4)
	for _, bin := range floorBins[1 : len(floorBins)-1] {
		p.write(uint32(bin), blockBits-1)
	}

	p.write(0, 6)              // one residue configuration
	p.write(1, 16)             // residue type 1
	p.write(0, 24)             // first bin
	p.write(blockHop, 24)      // exclusive end bin
	p.write(residueSize-1, 24) // partition size
	p.write(1, 6)              // two classes
	p.write(classBook, 8)
	p.write(0, 4) // class zero has no residue
	p.write(1, 4) // class one uses the residue book in pass zero
	p.write(residueBook, 8)

	p.write(0, 6)  // one mapping
	p.write(0, 16) // mapping type zero
	p.write(0, 1)  // one submap
	p.write(0, 1)  // independent channels
	p.write(0, 2)  // reserved bits
	p.write(0, 8)  // time placeholder
	p.write(0, 8)  // floor zero
	p.write(0, 8)  // residue zero

	p.write(0, 6)  // one mode
	p.write(0, 1)  // the short block size (both declared sizes are equal)
	p.write(0, 16) // Vorbis window
	p.write(0, 16) // MDCT
	p.write(0, 8)  // mapping zero
	p.write(1, 1)  // framing bit
	return p.data
}

type codeword struct {
	value uint32
	width uint
}

var residueBookCodes = func() [residueCodes]codeword {
	var result [residueCodes]codeword
	// A complete, canonical prefix tree. Its shortest branches favor zero
	// and the small residuals common in quiet spectral bins.
	distribution := [...]struct {
		width uint
		count int
	}{
		{width: 1, count: 1}, {width: 4, count: 2}, {width: 6, count: 8},
		{width: 7, count: 16}, {width: 9, count: 32},
		{width: 12, count: 59}, {width: 13, count: 394},
	}
	var value uint32
	var previous uint
	index := 0
	for _, group := range distribution {
		value <<= group.width - previous
		for range group.count {
			result[index] = codeword{value: bits.Reverse32(value) >> (32 - group.width), width: group.width}
			value++
			index++
		}
		previous = group.width
	}
	return result
}()

// Vorbis packs fields least significant bit first, including within each byte.
type packetBits struct {
	data []byte
	used uint // bits already written in the final byte; zero at a byte boundary
}

func (p *packetBits) write(value uint32, width uint) {
	for width > 0 {
		if p.used == 0 {
			p.data = append(p.data, 0)
		}
		n := min(width, 8-p.used)
		mask := uint32(1<<n) - 1
		p.data[len(p.data)-1] |= byte(value&mask) << p.used
		p.used = (p.used + n) % 8
		value >>= n
		width -= n
	}
}

func (p *packetBits) bookHeader(entries uint32) {
	p.write(0x564342, 24) // codebook sync pattern
	p.write(1, 16)        // scalar codewords
	p.write(entries, 24)
	p.write(0, 1) // explicit lengths
	p.write(0, 1) // every entry has a codeword
}
