// BeatGlow port from truehdd's truehd crate. See internal/truehd/LICENSE.md and internal/truehd/UPSTREAM.md.

package header

func xorBytes(data []byte) byte {
	var parity byte
	for _, b := range data {
		parity ^= b
	}
	return parity
}

// TrueHD advances the CRC through zero bits before XORing in each input
// byte. The substream, restart, and major sync use different polynomials.
func checksum8(data []byte) uint8 {
	crc := uint8(0xa2)
	for _, b := range data {
		crc = substreamCRCTable[crc] ^ b
	}
	return crc
}

var substreamCRCTable = func() [256]uint8 {
	var table [256]uint8
	for i := range table {
		value := uint8(i)
		for range 8 {
			value = value<<1 ^ (value>>7)*0x63
		}
		table[i] = value
	}
	return table
}()

func checksum16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		for range 8 {
			crc = crc<<1 ^ (crc>>15)*0x2d
		}
		crc ^= uint16(b)
	}
	return crc
}

func checksumRestart(data []byte, start, end int) uint8 {
	var crc uint8
	for pos := start; pos < end; pos++ {
		bit := (data[pos/8] >> (7 - pos%8)) & 1
		crc = crc<<1 ^ (crc>>7)*0x1d ^ bit
	}
	return crc
}
