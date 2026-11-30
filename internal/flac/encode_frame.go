package flac

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio/internal/crc"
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
func (e *FrameEncoder) AppendFrame(dst []byte, pcm [][]int32, count, rate, depth int, number uint32) []byte {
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
	sampleCode := frameDepthCode(depth)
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
	dst = e.appendSubframes(dst, pcm, count, depth)
	return binary.BigEndian.AppendUint16(dst, crc.Checksum16(dst[start:]))
}

func (e *FrameEncoder) appendSubframes(dst []byte, pcm [][]int32, count, depth int) []byte {
	// Subframes share one bitstream. Pad only after the last channel so
	// a short block can put a subframe header at a non-byte boundary.
	wire := frameBitWriter{dst: dst}
	e.residuals = slices.Grow(e.residuals[:0], 2*count)[:2*count]
	for _, plane := range pcm {
		samples := plane[:count]
		if constantSamples(samples) {
			wire.writeBits(0, 8)
			writeRawSamples(&wire, samples[:1], uint8(depth))
			continue
		}
		sub := chooseFixedSubframe(samples, depth, e.residuals)
		if sub.folded != nil {
			sub.write(&wire, samples, uint8(depth))
		} else {
			wire.writeBits(2, 8) // Verbatim subframe with zero wasted bits.
			writeRawSamples(&wire, samples, uint8(depth))
		}
	}
	wire.flush()
	return wire.dst
}

// frameBitWriter packs bits into full words before appending them to the
// frame, avoiding a writer call for each encoded byte.
type frameBitWriter struct {
	dst     []byte
	pending uint64
	nbits   uint8
}

// writeBits appends the lowest width bits of value, most significant bit first.
// width must be at most 64.
func (w *frameBitWriter) writeBits(value uint64, width uint8) {
	value &= (uint64(1) << width) - 1
	remaining := 64 - w.nbits
	if width < remaining {
		w.pending = w.pending<<width | value
		w.nbits += width
		return
	}
	tail := width - remaining
	word := w.pending<<remaining | value>>tail
	w.dst = binary.BigEndian.AppendUint64(w.dst, word)
	w.pending, w.nbits = value, tail
}

func (w *frameBitWriter) flush() {
	if w.nbits == 0 {
		return
	}
	var word [8]byte
	binary.BigEndian.PutUint64(word[:], w.pending<<(64-w.nbits))
	w.dst = append(w.dst, word[:(w.nbits+7)/8]...)
	w.pending, w.nbits = 0, 0
}

func writeRawSamples(wire *frameBitWriter, samples []int32, depth uint8) {
	if len(samples) == 0 {
		return
	}
	if wire.nbits%8 != 0 || depth%8 != 0 {
		for _, sample := range samples {
			wire.writeBits(uint64(uint32(sample)), depth)
		}
		return
	}

	// Byte-aligned samples can be written straight into the reserved frame
	// buffer. A prior subframe may have left unaligned bits, handled above.
	wire.flush()
	start := len(wire.dst)
	wire.dst = wire.dst[:start+len(samples)*int(depth/8)]
	dst := wire.dst[start:]
	switch depth {
	case 8:
		for i, sample := range samples {
			dst[i] = byte(sample)
		}
	case 16:
		for _, sample := range samples {
			binary.BigEndian.PutUint16(dst, uint16(sample))
			dst = dst[2:]
		}
	case 24:
		for _, sample := range samples {
			dst[0], dst[1], dst[2] = byte(sample>>16), byte(sample>>8), byte(sample)
			dst = dst[3:]
		}
	case 32:
		for _, sample := range samples {
			binary.BigEndian.PutUint32(dst, uint32(sample))
			dst = dst[4:]
		}
	}
}

func constantSamples(samples []int32) bool {
	for _, sample := range samples[1:] {
		if sample != samples[0] {
			return false
		}
	}
	return true
}

func frameDepthCode(depth int) byte {
	switch depth {
	case 8:
		return 1
	case 12:
		return 2
	case 16:
		return 4
	case 20:
		return 5
	case 24:
		return 6
	case 32:
		return 7
	default:
		return 0 // Read the depth from STREAMINFO.
	}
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
