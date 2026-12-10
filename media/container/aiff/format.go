package aiff

import (
	"encoding/binary"
	"math"

	"github.com/BeatGlow/audio/internal/iff"
)

// format and aifcFormat identify the AIFF and AIFF-C containers.
const (
	format     = "AIFF"
	aifcFormat = "AIFC"
)

// maxSampleRate bounds the supported AIFF sample rate.
const maxSampleRate = 1_048_575

// matchPrefix reports whether the prefix identifies the requested AIFF form.
func matchPrefix(prefix []byte, formType string) bool {
	return len(prefix) >= iff.FileHeaderSize && string(prefix[:4]) == form && string(prefix[8:12]) == formType
}

// sampleRate reads the sample rate from an AIFF COMM payload.
func sampleRate(common []byte) int {
	if len(common) < 18 {
		return 0
	}
	exponent := int(binary.BigEndian.Uint16(common[8:10]))
	if exponent < 16_383 || exponent > 16_402 {
		return 0
	}
	rate := math.Ldexp(float64(binary.BigEndian.Uint64(common[10:18])), exponent-16_383-63)
	sampleRate := int(rate)
	if sampleRate < 1 || sampleRate > maxSampleRate {
		return 0
	}
	return sampleRate
}
