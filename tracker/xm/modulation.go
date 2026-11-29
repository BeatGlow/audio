package xm

// FastTracker II's half-sine modulation table.
// Source: ft2-clone commit 4618354e61711150848552b9a89bfd2855276e53, src/ft2_tables.c.
// Copyright (c) 2016-2026, Olav Sørensen. See LICENSE.ft2.
var modulationSine = [...]uint8{
	0, 24, 49, 74, 97, 120, 141, 161, 180, 197, 212, 224, 235, 244, 250, 253,
	255, 253, 250, 244, 235, 224, 212, 197, 180, 161, 141, 120, 97, 74, 49, 24,
}

type modulationState struct {
	position, speed, depth, waveform uint8
}

func (v *modulationState) reset() {
	if v.waveform&4 == 0 {
		v.position = 0
	}
}

// Ramp tremolo uses the sign of the vibrato position in FastTracker 2.
func (v *modulationState) advance(shift uint, rampPosition uint8) int {
	position := v.position
	v.position += v.speed
	index := (position >> 2) & 31
	value := uint8(255)
	switch v.waveform & 3 {
	case 0:
		value = modulationSine[index]
	case 1:
		value = index << 3
		if rampPosition >= 128 {
			value = ^value
		}
	}
	delta := int(value) * int(v.depth) >> shift
	if position >= 128 {
		return -delta
	}
	return delta
}
