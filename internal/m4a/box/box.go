// SPDX-License-Identifier: MIT

// Package box parses ISO Base Media File Format boxes for the AAC demuxer.
package box

// FourCC is a four-character box or brand code, stored as raw bytes.
type FourCC [4]byte

// NewFourCC builds a FourCC from s. s should be exactly four bytes; a shorter
// string is right-padded with NUL and a longer one is truncated to four bytes.
func NewFourCC(s string) FourCC {
	var f FourCC
	copy(f[:], s)
	return f
}

// String returns the four bytes of the code as a string.
func (f FourCC) String() string {
	return string(f[:])
}
