package aiff

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
)

const (
	// IMA4Frames is the number of PCM frames in one group of IMA4 packets.
	IMA4Frames = 64
	// IMA4Bytes is the size of one channel's IMA4 packet.
	IMA4Bytes     = 2 + IMA4Frames/2
	predictorMask = 0xff80
	indexMask     = 0x7f
)

// The step and index tables are from the IMA Recommended Practices for
// Enhancing Digital Audio Compatibility (rev. 3.00, Appendix D, section 6).
var imaStep = [...]int{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31,
	34, 37, 41, 45, 50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143,
	157, 173, 190, 209, 230, 253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658,
	724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066, 2272, 2499, 2749, 3024,
	3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

var imaIndexDelta = [...]int{-1, -1, -1, -1, 2, 4, 6, 8}

type imaState struct {
	predictor int
	index     int
}

// DecodeIMA4Packet expands one channel packet as described by Apple TN1081.
// The packet header seeds its signed predictor and quantizer step index.
func DecodeIMA4Packet(dst []int32, packet []byte) error {
	header := binary.BigEndian.Uint16(packet)
	state := imaState{
		predictor: int(int16(header & predictorMask)),
		index:     int(header & indexMask),
	}
	if state.index >= len(imaStep) {
		return fmt.Errorf("AIFF-C IMA4 step index %d out of range", state.index)
	}
	for i, code := range packet[2:IMA4Bytes] {
		dst[2*i] = state.advance(code & 15)
		dst[2*i+1] = state.advance(code >> 4)
	}
	return nil
}

// EncodeIMA4Packets writes one channel packet per plane, in plane order.
func EncodeIMA4Packets(dst []byte, src audio.Buffer[int32]) {
	for ch, plane := range src {
		packet := dst[ch*IMA4Bytes : (ch+1)*IMA4Bytes]
		// Start near the first sample and choose a step from the early
		// differences. Every packet can be decoded from its own header.
		predictor := uint16(int16(plane[0])) & predictorMask
		state := imaState{
			predictor: int(int16(predictor)),
			index:     initialIMA4Index(plane, int(int16(predictor))),
		}
		binary.BigEndian.PutUint16(packet, predictor|uint16(state.index))
		for i := range IMA4Frames / 2 {
			first := state.quantize(int(plane[2*i]))
			second := state.quantize(int(plane[2*i+1]))
			packet[i+2] = first | second<<4
		}
	}
}

func initialIMA4Index(plane []int32, previous int) int {
	peak := 0
	for _, sample := range plane[:8] {
		delta := int(sample) - previous
		peak = max(peak, delta, -delta)
		previous = int(sample)
	}
	index, _ := slices.BinarySearch(imaStep[:], (peak+1)/2)
	return min(index, len(imaStep)-1)
}

func (s *imaState) quantize(sample int) byte {
	delta := sample - s.predictor
	var code byte
	if delta < 0 {
		code = 8
		delta = -delta
	}
	step := imaStep[s.index]
	for mask := byte(4); mask != 0; mask >>= 1 {
		if delta >= step {
			code |= mask
			delta -= step
		}
		step >>= 1
	}
	s.advance(code)
	return code
}

func (s *imaState) advance(code byte) int32 {
	step := imaStep[s.index]
	// Add step, step/2 and step/4 for the magnitude bits and step/8 always,
	// with masks instead of branches. The sign bit negates the sum.
	delta := step>>3 +
		step&-int(code>>2&1) +
		(step>>1)&-int(code>>1&1) +
		(step>>2)&-int(code&1)
	sign := -int(code >> 3)
	delta = (delta ^ sign) - sign
	s.predictor = min(max(s.predictor+delta, -32768), 32767)
	s.index = min(max(s.index+imaIndexDelta[code&7], 0), len(imaStep)-1)
	return int32(s.predictor)
}
