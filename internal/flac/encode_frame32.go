package flac

import (
	"encoding/binary"
	"math/bits"
	"slices"
)

// AppendFrame32 appends an independent-channel, fixed-block FLAC frame
// containing signed 32-bit PCM. The caller supplies valid planes, a block
// length, a sample rate, and a frame number of at most 31 bits.
func AppendFrame32(dst []byte, pcm [][]int32, count, rate int, number uint32) []byte {
	dst = slices.Grow(dst, 16+len(pcm)*(1+4*count))
	start := len(dst)
	blockCode := byte(12) // 4096 samples.
	switch {
	case count <= 256:
		blockCode = 6
	case count != 4096:
		blockCode = 7
	}
	rateCode, rateValue := frameRateCode(rate)
	sampleCode := byte(7 << 1) // 32 bits per sample, followed by a reserved zero bit.
	dst = append(dst, 0xff, 0xf8, blockCode<<4|rateCode, byte(len(pcm)-1)<<4|sampleCode)
	dst = appendFrameNumber(dst, number)
	switch blockCode {
	case 6:
		dst = append(dst, byte(count-1))
	case 7:
		dst = binary.BigEndian.AppendUint16(dst, uint16(count-1))
	}
	switch rateCode {
	case 12:
		dst = append(dst, byte(rateValue))
	case 13, 14:
		dst = binary.BigEndian.AppendUint16(dst, rateValue)
	}

	var crc8 byte
	for _, b := range dst[start:] {
		crc8 = Update8(crc8, b)
	}
	dst = append(dst, crc8)
	for _, plane := range pcm {
		samples := plane[:count]
		first := samples[0]
		constant := true
		for _, sample := range samples[1:] {
			if sample != first {
				constant = false
				break
			}
		}
		if constant {
			dst = append(dst, 0)
			dst = binary.BigEndian.AppendUint32(dst, uint32(first))
			continue
		}
		dst = append(dst, 2) // Verbatim subframe, with zero wasted bits.
		for _, sample := range samples {
			dst = binary.BigEndian.AppendUint32(dst, uint32(sample))
		}
	}
	return binary.BigEndian.AppendUint16(dst, updateBlock(0, dst[start:]))
}

func frameRateCode(rate int) (byte, uint16) {
	for code, value := range sampleRateTable[1:] {
		if rate == value {
			return byte(code + 1), 0
		}
	}
	switch {
	case rate <= 255000 && rate%1000 == 0:
		return 12, uint16(rate / 1000)
	case rate <= 65535:
		return 13, uint16(rate)
	case rate <= 655350 && rate%10 == 0:
		return 14, uint16(rate / 10)
	default:
		return 0, 0 // Read the rate from STREAMINFO.
	}
}

func appendFrameNumber(dst []byte, number uint32) []byte {
	if number < 0x80 {
		return append(dst, byte(number))
	}
	var encoded [6]byte
	count := (bits.Len32(number) + 3) / 5
	for i := count - 1; i > 0; i-- {
		encoded[i] = 0x80 | byte(number&0x3f)
		number >>= 6
	}
	encoded[0] = byte(0xff<<(8-count)) | byte(number)
	return append(dst, encoded[:count]...)
}
