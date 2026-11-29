// Package gf1 provides the fixed-point sample and mixer operations shared
// by tracker drivers that target the Gravis Ultrasound GF1.
package gf1

const (
	AddressFractionBits = 9
	AddressUnit         = 1 << AddressFractionBits
	AddressMask         = AddressUnit - 1

	// VoiceClock is the GF1 sample clock multiplied by its active voice count.
	VoiceClock = 44100 * 14
)

// StereoPan contains the attenuation for the left and right output.
type StereoPan struct {
	Left, Right int
}

var panAttenuation = [...]int{0, 13, 26, 41, 57, 75, 94, 116, 141, 169, 203, 244, 297, 372, 500, 4095}

// Pan returns the attenuation for a four-bit GF1 balance register.
func Pan(register uint8) StereoPan {
	index := int(register & 15)
	return StereoPan{
		Left:  panAttenuation[index],
		Right: panAttenuation[15-index],
	}
}

// Interpolate combines adjacent signed samples at the address fraction.
func Interpolate(a, b int, address uint32) int {
	return a + ((b - a) * int(address&AddressMask) >> AddressFractionBits)
}

// Attenuate applies the GF1's logarithmic volume and panning.
func Attenuate(sample, level, pan int) int {
	volume := max(level-pan, 0)
	return sample * (256 + (volume & 255)) >> (24 - (volume >> 8))
}

// Normalize clamps the integer accumulator before it is resampled.
func Normalize(value int) float32 {
	return float32(min(max(value, -32768), 32767)) / 32768
}
