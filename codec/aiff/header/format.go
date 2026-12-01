package header

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/codec/wave/header"
)

// Format and AIFCFormat identify the AIFF and AIFF-C containers.
const (
	Format     = "AIFF"
	AIFCFormat = "AIFC"
)

// Identifier is the codec name for Apple IMA 4:1 ADPCM.
const Identifier = "IMA4"

// MaxSampleRate bounds the supported AIFF sample rate.
const MaxSampleRate = 1_048_575

// MatchPrefix reports whether the prefix identifies the requested AIFF form.
func MatchPrefix(prefix []byte, formType string) bool {
	return len(prefix) >= iff.FileHeaderSize && string(prefix[:4]) == form && string(prefix[8:12]) == formType
}

// SampleFormat describes the encoded sample mapping in a COMM chunk.
type SampleFormat struct {
	Codec         string
	Bits          int
	Order         binary.ByteOrder
	FloatingPoint bool
}

// ParseSampleFormat reads the AIFF or AIFF-C sample mapping.
func ParseSampleFormat(compression string, bits int) (SampleFormat, bool) {
	sample := SampleFormat{Codec: header.Identifier, Bits: bits, Order: binary.BigEndian}
	switch compression {
	case "", "NONE", "twos":
	case "sowt":
		sample.Order = binary.LittleEndian
	case "fl32", "FL32":
		sample.Bits, sample.FloatingPoint = 32, true
	case "fl64", "FL64":
		sample.Bits, sample.FloatingPoint = 64, true
	case "alaw", "ALAW":
		sample.Codec, sample.Bits = header.ALawIdentifier, 16
	case "ulaw", "ULAW":
		sample.Codec, sample.Bits = header.MuLawIdentifier, 16
	case "ima4":
		sample.Codec, sample.Bits = Identifier, 16
	default:
		return SampleFormat{}, false
	}
	return sample, sample.Bits >= 1 && sample.Bits <= 32 || sample.FloatingPoint
}

// SampleRate reads the sample rate from an AIFF COMM payload.
func SampleRate(common []byte) int {
	if len(common) < 18 {
		return 0
	}
	exponent := int(binary.BigEndian.Uint16(common[8:10]))
	if exponent < 16_383 || exponent > 16_402 {
		return 0
	}
	rate := math.Ldexp(float64(binary.BigEndian.Uint64(common[10:18])), exponent-16_383-63)
	sampleRate := int(rate)
	if sampleRate < 1 || sampleRate > MaxSampleRate {
		return 0
	}
	return sampleRate
}

// Inspect returns the encoded PCM mapping and on-disk sample rate.
func Inspect(file io.ReaderAt, size int64, compressed bool) (string, int) {
	var common [22]byte
	n := iff.ReadChunk(file, size, "COMM", binary.BigEndian, common[:])
	if n < 18 || compressed && n < len(common) {
		return "", 0
	}
	var compression string
	if compressed {
		compression = string(common[18:])
	}
	pcm, ok := ParseSampleFormat(compression, int(binary.BigEndian.Uint16(common[6:])))
	if !ok {
		return "", 0
	}
	return pcm.Codec, SampleRate(common[:])
}
