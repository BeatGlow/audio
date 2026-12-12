package mpegts

// crcTable is the byte-wise table of the CRC_32 of ITU-T H.222.0 Annex A,
// the generator x^32 + x^26 + x^23 + x^22 + x^16 + x^12 + x^11 + x^10 + x^8 +
// x^7 + x^5 + x^4 + x^2 + x + 1 (0x04C11DB7), processed most significant bit
// first.
var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc32 runs the decoder model of ITU-T H.222.0 Annex A.1 over p. The
// registers start at all ones. A section whose bytes, including its CRC_32
// field, leave the registers at zero is intact.
func crc32(p []byte) uint32 {
	c := ^uint32(0)
	for _, b := range p {
		c = c<<8 ^ crcTable[byte(c>>24)^b]
	}
	return c
}
