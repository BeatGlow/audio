package golden_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// The Ogg encoders pick a random stream serial number, which also changes
// every page checksum. normalizeOgg returns a copy with both fields cleared,
// after checking them, so that the rest of the output can be compared.
// Output that is not a complete Ogg stream is returned unchanged.
func normalizeOgg(data []byte, prefix int) ([]byte, string) {
	if len(data) < prefix || !bytes.HasPrefix(data[prefix:], []byte("OggS")) {
		return data, ""
	}
	out := bytes.Clone(data)
	var serials []uint32
	pages, badCRC := 0, 0
	for page := out[prefix:]; len(page) != 0; pages++ {
		const header = 27
		if len(page) < header || string(page[:4]) != "OggS" || len(page) < header+int(page[26]) {
			return data, "malformed"
		}
		size := header + int(page[26])
		for _, lacing := range page[header:size] {
			size += int(lacing)
		}
		if len(page) < size {
			return data, "malformed"
		}
		serial := binary.LittleEndian.Uint32(page[14:])
		if len(serials) == 0 || serials[len(serials)-1] != serial {
			serials = append(serials, serial)
		}
		stored := binary.LittleEndian.Uint32(page[22:])
		clear(page[22:26])
		if oggCRC(page[:size]) != stored {
			badCRC++
		}
		clear(page[14:18])
		page = page[size:]
	}
	return out, fmt.Sprintf("pages=%d serials=%d bad-crc=%d", pages, len(serials), badCRC)
}

func oggCRC(data []byte) uint32 {
	var crc uint32
	for _, b := range data {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
