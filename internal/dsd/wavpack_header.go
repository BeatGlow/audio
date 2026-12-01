package dsd

import "encoding/binary"

// WavPackHeaderSize is the size of the fixed WavPack block header.
const WavPackHeaderSize = 32

// IsWavPackDSD reports whether a WavPack block declares DSD samples.
func IsWavPackDSD(prefix []byte) bool {
	return len(prefix) >= WavPackHeaderSize && string(prefix[:4]) == "wvpk" &&
		binary.LittleEndian.Uint32(prefix[24:])&0x80000000 != 0
}
