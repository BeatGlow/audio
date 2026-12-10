package opl

import "fmt"

// Variant selects the Yamaha FM chip that a Chip emulates.
type Variant uint8

const (
	// YM3526 is the OPL. It has no wave select register: every operator
	// is a sine.
	YM3526 Variant = iota + 1
	// Y8950 is the MSX-Audio: the YM3526 FM part plus ADPCM playback from
	// 256 KiB of sample RAM (see the package docs). Recording, the AD/DA
	// converter, the keyboard and the I/O ports are not emulated.
	Y8950
	// YM3812 is the OPL2.
	YM3812
	// YMF262 is the OPL3. With NEW ($105 bit 0) clear it is compatible
	// with the YM3812; with NEW set, register array 1 (0x100 to 0x1ff)
	// adds nine channels, wave select has eight waveforms, $104 joins
	// channel pairs into four-operator channels and $C0 bits 4 and 5 (A
	// and B) send a channel to the left and the right side. Bits 6 and 7
	// (C and D) do not reach the stereo output.
	YMF262
)

// Valid reports whether v names a supported chip.
func (v Variant) Valid() bool { return YM3526 <= v && v <= YMF262 }

func (v Variant) String() string {
	switch v {
	case YM3526:
		return "YM3526"
	case Y8950:
		return "Y8950"
	case YM3812:
		return "YM3812"
	case YMF262:
		return "YMF262"
	}
	return fmt.Sprintf("Variant(%d)", uint8(v))
}
