package flac

import (
	"math/bits"
)

// Frame-header fields and lookup tables are defined in RFC 9639 section 9.1.
var sampleRateTable = [...]int{0, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000}

var frameDepthTable = [...]int{0, 8, 12, 0, 16, 20, 24, 32}

type frameHeader struct {
	sampleRate int
	blockSize  int
	depth      int
	channels   int
	assignment byte
	variable   bool   // The number counts samples, not frames.
	number     uint64 // Frame or first sample number.
}

func readFrameHeader(r *Reader, info StreamInfo) (frameHeader, error) {
	first, err := r.ReadBits(8)
	if err != nil {
		return frameHeader{}, err
	}
	if first != 0xff {
		return frameHeader{}, ErrUnsupported
	}

	fields := headerReader{bits: r, crc: frameCRC8Table[byte(first)]}
	second, err := fields.read(8)
	if err != nil {
		return frameHeader{}, err
	}
	if byte(second)&0xfe != 0xf8 {
		return frameHeader{}, ErrUnsupported
	}

	codes, err := fields.read(16)
	if err != nil {
		return frameHeader{}, err
	}
	blockCode := byte(codes >> 12)
	rateCode := byte(codes>>8) & 15
	assignment := byte(codes>>4) & 15
	depthCode := byte(codes>>1) & 7
	if codes&1 != 0 || blockCode == 0 || rateCode == 15 || assignment > 10 || depthCode == 3 {
		return frameHeader{}, ErrUnsupported
	}

	variable := second&1 != 0
	number, err := fields.readNumber(variable)
	if err != nil {
		return frameHeader{}, err
	}
	blockSize, err := fields.blockSize(blockCode)
	if err != nil {
		return frameHeader{}, err
	}
	rate, err := fields.sampleRate(rateCode, info.SampleRate)
	if err != nil {
		return frameHeader{}, err
	}
	depth := frameDepthTable[depthCode]
	if depthCode == 0 {
		depth = info.BitDepth
	}
	if rate == 0 || depth < 4 || depth > 32 {
		return frameHeader{}, ErrUnsupported
	}

	checksum, err := r.ReadBits(8)
	if err != nil {
		return frameHeader{}, frameDataError(err)
	}
	if byte(checksum) != fields.crc {
		return frameHeader{}, ErrCRCMismatch
	}

	channels := int(assignment) + 1
	if assignment >= 8 {
		channels = 2
	}
	return frameHeader{
		blockSize: blockSize, sampleRate: rate, depth: depth,
		channels: channels, assignment: assignment,
		variable: variable, number: number,
	}, nil
}

type headerReader struct {
	bits *Reader
	crc  byte
}

func (h *headerReader) read(width uint) (uint64, error) {
	value, err := h.bits.ReadBits(width)
	if err != nil {
		return 0, frameDataError(err)
	}
	for width != 0 {
		width -= 8
		h.crc = frameCRC8Table[h.crc^byte(value>>width)]
	}
	return value, nil
}

func (h *headerReader) readNumber(variable bool) (uint64, error) {
	first, err := h.read(8)
	if err != nil || first < 0x80 {
		return first, err
	}
	octets := bits.LeadingZeros8(^byte(first))
	if octets < 2 || octets > 7 || octets == 7 && !variable {
		return 0, ErrUnsupported
	}

	number := first & ((1 << (7 - octets)) - 1)
	for range octets - 1 {
		next, err := h.read(8)
		if err != nil {
			return 0, err
		}
		if next&0xc0 != 0x80 {
			return 0, ErrUnsupported
		}
		number = number<<6 | next&0x3f
	}
	minimum := [...]uint64{0, 0, 1 << 7, 1 << 11, 1 << 16, 1 << 21, 1 << 26, 1 << 31}
	if number < minimum[octets] {
		return 0, ErrUnsupported
	}
	return number, nil
}

func (h *headerReader) blockSize(code byte) (int, error) {
	switch {
	case code == 1:
		return 192, nil
	case code < 6:
		return 144 << code, nil
	case code < 8:
		width := 8 * uint(code-5)
		value, err := h.read(width)
		if err != nil {
			return 0, err
		}
		if value == 65535 {
			return 0, ErrUnsupported
		}
		return int(value) + 1, nil
	default:
		return 1 << code, nil
	}
}

func (h *headerReader) sampleRate(code byte, streamRate int) (int, error) {
	switch {
	case code == 0:
		return streamRate, nil
	case code < 12:
		return sampleRateTable[code], nil
	case code == 12:
		value, err := h.read(8)
		return int(value) * 1000, err
	default:
		value, err := h.read(16)
		if code == 14 {
			value *= 10
		}
		return int(value), err
	}
}

// RFC 9639 section 9.1.8: x^8 + x^2 + x + 1.
var frameCRC8Table = func() [256]byte {
	var table [256]byte
	for index := range table {
		value := byte(index)
		for range 8 {
			if value&0x80 != 0 {
				value = value<<1 ^ 0x07
			} else {
				value <<= 1
			}
		}
		table[index] = value
	}
	return table
}()
