package flac

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/icza/bitio"
)

// FrameEncoder reuses the scratch buffers for fixed predictor analysis across
// channels and frames of one stream.
type FrameEncoder struct {
	residuals []uint32
}

// AppendFrame appends an independent-channel, fixed-block FLAC frame. It uses
// constant, fixed predictor with Rice coding, or verbatim subframes. The caller
// supplies valid signed PCM planes, a block length, a sample rate, a bit depth,
// and a frame number of at most 31 bits. STREAMINFO supplies the sample depth
// when the frame omits it.
func (e *FrameEncoder) AppendFrame(dst []byte, pcm [][]int32, count, rate, depth int, number uint32) ([]byte, error) {
	subframeBits := len(pcm) * (8 + count*depth)
	dst = slices.Grow(dst, 17+(subframeBits+7)/8)
	start := len(dst)
	blockCode := byte(12) // 4096 samples.
	switch {
	case count <= 256:
		blockCode = 6
	case count != 4096:
		blockCode = 7
	}
	rateCode, rateValue := frameRateCode(rate)
	var sampleCode byte // Use the STREAMINFO depth.
	if depth == 32 {
		sampleCode = 7
	}
	dst = append(dst, 0xff, 0xf8, blockCode<<4|rateCode, byte(len(pcm)-1)<<4|sampleCode<<1)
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
	dst, err := e.appendSubframes(dst, pcm, count, depth)
	if err != nil {
		return nil, err
	}
	return binary.BigEndian.AppendUint16(dst, updateBlock(0, dst[start:])), nil
}

func (e *FrameEncoder) appendSubframes(dst []byte, pcm [][]int32, count, depth int) ([]byte, error) {
	// Subframes share one bitstream. Pad only after the last channel so
	// a short block can put a subframe header at a non-byte boundary.
	buffer := bytes.NewBuffer(dst)
	wire := bitio.NewWriter(buffer)
	e.residuals = slices.Grow(e.residuals[:0], 2*count)[:2*count]
	for _, plane := range pcm {
		samples := plane[:count]
		if constantSamples(samples) {
			wire.TryWriteByte(0)
			writeRawSamples(wire, samples[:1], uint8(depth))
			continue
		}
		sub := chooseFixedSubframe(samples, depth, e.residuals)
		if sub.folded != nil {
			sub.write(wire, samples, uint8(depth))
		} else {
			wire.TryWriteByte(2) // Verbatim subframe with zero wasted bits.
			writeRawSamples(wire, samples, uint8(depth))
		}
	}
	if wire.TryError != nil {
		return nil, wire.TryError
	}
	if _, err := wire.Align(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func constantSamples(samples []int32) bool {
	for _, sample := range samples[1:] {
		if sample != samples[0] {
			return false
		}
	}
	return true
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
