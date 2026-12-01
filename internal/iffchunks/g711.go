package iffchunks

import "math/bits"

// ALawCodecName and MuLawCodecName identify the G.711 mappings.
const (
	ALawCodecName  = "A-law"
	MuLawCodecName = "mu-law"
)

// G.711 Tables 1 and 2 express A-law and mu-law in 13- and 14-bit
// units respectively. Audio containers expose the linear samples scaled to 16 bits.
var (
	aLawTable  = g711Expansion(false)
	muLawTable = g711Expansion(true)
)

func g711Expansion(muLaw bool) [256]int16 {
	var table [256]int16
	for i := range table {
		if muLaw {
			// Restore segment and interval by undoing the wire complement.
			code := 255 - i
			segment := (code >> 4) & 7
			magnitude := ((2*(code&15) + 33) << segment) - 33
			if code >= 128 {
				magnitude = -magnitude
			}
			table[i] = int16(4 * magnitude)
			continue
		}
		code := i ^ 0x55
		segment := (code >> 4) & 7
		magnitude := 2*(code&15) + 1
		if segment != 0 {
			magnitude = (magnitude + 32) << (segment - 1)
		}
		if code < 128 {
			magnitude = -magnitude
		}
		table[i] = int16(8 * magnitude)
	}
	return table
}

// DecodeALaw expands one A-law code to signed 16-bit PCM.
func DecodeALaw(code byte) int32 { return int32(aLawTable[code]) }

// DecodeMuLaw expands one mu-law code to signed 16-bit PCM.
func DecodeMuLaw(code byte) int32 { return int32(muLawTable[code]) }

// EncodeALaw converts a signed 16-bit PCM value to A-law.
func EncodeALaw(sample int32) byte {
	// Use 13-bit signed input and the lower edge of each interval.
	level := sample >> 3
	sign := byte(0x80)
	if level < 0 {
		sign = 0
		level = -level - 1
	}
	segment := max(0, bits.Len32(uint32(level))-5)
	interval := byte(level>>max(1, segment)) & 15
	return (sign | byte(segment<<4) | interval) ^ 0x55
}

// EncodeMuLaw converts a signed 16-bit PCM value to mu-law.
func EncodeMuLaw(sample int32) byte {
	// Bias the 14-bit magnitude by 33 to find the segment and interval.
	level := sample >> 2
	sign := byte(0)
	if level < 0 {
		sign = 0x80
		level = -level
	}
	biased := uint32(min(level+33, 8191))
	segment := bits.Len32(biased) - 6
	interval := byte(biased>>(segment+1)) & 15
	return ^(sign | byte(segment<<4) | interval)
}
