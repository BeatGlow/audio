// Package crc computes FLAC frame and Ogg page checksums.
//
// Derived from github.com/tphakala/simd/crc v1.16.0. See LICENSE.
package crc

// poly16 is the CRC-16 generator polynomial x^16+x^15+x^2+1 (0x8005) without its
// implicit x^16 term (the full 17-bit form is 0x18005).
const poly16 = 0x8005

const (
	// bitsPerByte is the MSB-first byte stride: folding one byte into the CRC
	// shifts the 16-bit register left by one byte and indexes on the byte that
	// falls out of the top.
	bitsPerByte = 8

	// blockBytes is the carry-less-multiply fold stride and the width of the
	// 128-bit accumulator in bytes.
	blockBytes = 16
)

var (
	table16  [256]uint16
	table16x [16][256]uint16
)

func init() {
	for i := range 256 {
		c := uint16(i) << bitsPerByte
		for range bitsPerByte {
			if c&0x8000 != 0 {
				c = (c << 1) ^ poly16
			} else {
				c <<= 1
			}
		}
		table16[i] = c
	}

	// Slice-by-16 derived tables: table16x[0] == table16; table16x[n][b] is the
	// CRC-16 of byte b followed by n zero bytes, so sixteen input bytes fold in
	// one step. MSB-first, no reflection, matching update16.
	for b := range 256 {
		table16x[0][b] = table16[b]
	}
	for n := 1; n < 16; n++ {
		for b := range 256 {
			prev := table16x[n-1][b]
			table16x[n][b] = (prev << bitsPerByte) ^ table16[byte(prev>>bitsPerByte)]
		}
	}
}

// update16 folds one byte into a running CRC-16.
func update16(c uint16, b byte) uint16 {
	return (c << bitsPerByte) ^ table16[byte(c>>bitsPerByte)^b]
}

// Checksum16 returns the CRC-16 of p (polynomial 0x8005, init 0, MSB-first,
// no reflection). It is bit-identical to a byte-at-a-time reference loop and
// allocation-free.
func Checksum16(p []byte) uint16 {
	return checksum16(p)
}

// checksum16Go is the pure-Go slice-by-16 reference. It is the fallback on
// architectures without a carry-less-multiply instruction and the final
// reduction step shared by the SIMD kernels.
func checksum16Go(p []byte) uint16 {
	return Update16(0, p)
}

// Update16 extends a running FLAC CRC-16 with p using portable slicing-by-16.
func Update16(c uint16, p []byte) uint16 {
	for len(p) >= blockBytes {
		c = table16x[15][byte(c>>bitsPerByte)^p[0]] ^
			table16x[14][byte(c)^p[1]] ^
			table16x[13][p[2]] ^
			table16x[12][p[3]] ^
			table16x[11][p[4]] ^
			table16x[10][p[5]] ^
			table16x[9][p[6]] ^
			table16x[8][p[7]] ^
			table16x[7][p[8]] ^
			table16x[6][p[9]] ^
			table16x[5][p[10]] ^
			table16x[4][p[11]] ^
			table16x[3][p[12]] ^
			table16x[2][p[13]] ^
			table16x[1][p[14]] ^
			table16x[0][p[15]]
		p = p[16:]
	}
	for _, b := range p {
		c = update16(c, b)
	}
	return c
}
