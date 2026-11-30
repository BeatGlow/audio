package crc

import "encoding/binary"

// ChecksumOgg returns the non-reflected Ogg page CRC-32 (polynomial 0x04c11db7,
// initial and final XOR zero). The caller clears the checksum field first.
func ChecksumOgg(page []byte) uint32 {
	return checksumOgg(page)
}

// Ogg uses the non-reflected CRC-32 polynomial with no initial or final XOR.
var oggTable = func() [16][256]uint32 {
	var table [16][256]uint32
	for i := range table[0] {
		crc := uint32(i) << 24
		for range 8 {
			high := crc >> 31
			crc <<= 1
			if high != 0 {
				crc ^= 0x04c11db7
			}
		}
		table[0][i] = crc
	}
	// Table n includes the contribution from n following zero bytes.
	for n := 1; n < len(table); n++ {
		for i, crc := range table[n-1] {
			table[n][i] = crc<<8 ^ table[0][byte(crc>>24)]
		}
	}
	return table
}()

func checksumOggGo(page []byte) uint32 {
	var crc uint32
	for len(page) >= 16 {
		crc ^= binary.BigEndian.Uint32(page)
		a := oggTable[15][byte(crc>>24)] ^ oggTable[14][byte(crc>>16)] ^
			oggTable[13][byte(crc>>8)] ^ oggTable[12][byte(crc)]
		b := oggTable[11][page[4]] ^ oggTable[10][page[5]] ^
			oggTable[9][page[6]] ^ oggTable[8][page[7]]
		c := oggTable[7][page[8]] ^ oggTable[6][page[9]] ^
			oggTable[5][page[10]] ^ oggTable[4][page[11]]
		d := oggTable[3][page[12]] ^ oggTable[2][page[13]] ^
			oggTable[1][page[14]] ^ oggTable[0][page[15]]
		crc = (a ^ b) ^ (c ^ d)
		page = page[16:]
	}
	// Fold the first eight tail bytes together when present.
	if len(page) >= 8 {
		crc ^= binary.BigEndian.Uint32(page)
		crc = oggTable[7][byte(crc>>24)] ^
			oggTable[6][byte(crc>>16)] ^
			oggTable[5][byte(crc>>8)] ^
			oggTable[4][byte(crc)] ^
			oggTable[3][page[4]] ^
			oggTable[2][page[5]] ^
			oggTable[1][page[6]] ^
			oggTable[0][page[7]]
		page = page[8:]
	}
	for _, value := range page {
		crc = crc<<8 ^ oggTable[0][byte(crc>>24)^value]
	}
	return crc
}
