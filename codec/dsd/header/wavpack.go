package header

import (
	"encoding/binary"
	"io"
	"math"
)

// WavPackHeaderSize is the size of the fixed WavPack block header.
const WavPackHeaderSize = 32

// IsWavPackDSD reports whether a WavPack block declares DSD samples.
func IsWavPackDSD(prefix []byte) bool {
	return len(prefix) >= WavPackHeaderSize && string(prefix[:4]) == "wvpk" &&
		binary.LittleEndian.Uint32(prefix[24:])&0x80000000 != 0
}

// WavPackSampleRate reads the DSD bit rate declared in a WavPack block.
func WavPackSampleRate(input io.ReaderAt, header []byte, size int64) int {
	if !IsWavPackDSD(header) {
		return 0
	}
	rates := [...]uint32{6000, 8000, 9600, 11025, 12000, 16000, 22050, 24000, 32000,
		44100, 48000, 64000, 88200, 96000, 192000, 0}
	baseRate := rates[binary.LittleEndian.Uint32(header[24:])>>23&15]
	end := min(size, int64(binary.LittleEndian.Uint32(header[4:]))+8)
	var word [4]byte
	var multiplier uint8
	found := false
	for offset := int64(WavPackHeaderSize); offset <= end-2; {
		if _, err := input.ReadAt(word[:2], offset); err != nil {
			break
		}
		id, length := word[0], int64(word[1])*2
		offset += 2
		if id&0x80 != 0 {
			if offset > end-2 {
				break
			}
			if _, err := input.ReadAt(word[:2], offset); err != nil {
				break
			}
			length += int64(binary.LittleEndian.Uint16(word[:])) << 9
			offset += 2
		}
		if id&0x40 != 0 {
			length--
		}
		if length < 0 || length > end-offset {
			break
		}
		switch id & 0x3f {
		case 0x0e:
			if length >= 2 {
				_, err := input.ReadAt(word[:1], offset)
				multiplier, found = word[0], err == nil && word[0] <= 31
			}
		case 0x27:
			if length == 3 || length == 4 {
				if _, err := input.ReadAt(word[:4], offset); err == nil {
					baseRate = uint32(word[0]) | uint32(word[1])<<8 | uint32(word[2])<<16
					if length == 4 {
						baseRate |= uint32(word[3]&0x7f) << 24
					}
				}
			}
		}
		if found && baseRate != 0 {
			rate := uint64(baseRate) << (multiplier + 3)
			if rate <= math.MaxInt32 && SupportedRate(uint32(rate)) {
				return int(rate)
			}
			break
		}
		offset += length + length&1
	}
	return 0
}
