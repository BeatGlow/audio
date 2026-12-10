// Package opl emulates the Yamaha OPL family of FM chips.
//
// A [Chip] emulates the YM3526 (OPL), Y8950 (MSX-Audio), YM3812 (OPL2) or
// YMF262 (OPL3), with rhythm mode, the YMF262's OPL3 mode and the Y8950's
// ADPCM playback. [Timers] models timer 1, timer 2 and their status bits.
// CSM speech synthesis is not emulated; the CSM bit ($08 bit 7) is stored
// and ignored.
//
// A Chip runs at the native [RateHz]. [Output] resamples it to a requested
// rate.
//
// # Y8950 sample RAM
//
// The Y8950's 256 KiB of sample RAM is loaded through the registers as on the
// chip (Y8950 application manual, page 34, 3-7 (3) (a)): $07 = $60 selects
// memory write mode, $09 and $0A set the start address and $0B and $0C the
// stop address in units of 4 bytes, and each $0F write stores one byte.
// Synthesis from memory starts with $07 = $A0, or $B0 to repeat.
package opl
