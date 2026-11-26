package flac

// FLAC uses CRC-8 (poly x^8+x^2+x^1+1 = 0x07, init 0) over each frame header and
// CRC-16 (poly x^16+x^15+x^2+1 = 0x8005, init 0) over each whole frame. Both are
// MSB-first with no input/output reflection.

const crc16Poly = 0x8005

var (
	table8  [256]uint8
	table16 [256]uint16
)

func init() {
	for i := range 256 {
		c8 := uint8(i)
		for range 8 {
			if c8&0x80 != 0 {
				c8 = (c8 << 1) ^ 0x07
			} else {
				c8 <<= 1
			}
		}
		table8[i] = c8

		c16 := uint16(i) << 8
		for range 8 {
			if c16&0x8000 != 0 {
				c16 = (c16 << 1) ^ crc16Poly
			} else {
				c16 <<= 1
			}
		}
		table16[i] = c16
	}
}

// Update8 folds one byte into a running CRC-8.
func Update8(crc, b uint8) uint8 { return table8[crc^b] }

// Update16 folds one byte into a running CRC-16.
func Update16(crc uint16, b byte) uint16 {
	return (crc << 8) ^ table16[byte(crc>>8)^b]
}
