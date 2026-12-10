package songlengths

import (
	"crypto/md5"
	"encoding/binary"
)

// MD5 returns the HVSC fingerprint of a SID file: the MD5 of the whole file,
// as used by Songlengths.md5 since HVSC release 68.
func MD5(sid []byte) [16]byte { return md5.Sum(sid) }

// Limits of the old fingerprint: it reads at most a full 64 KiB C64 image
// plus load address behind the longest header.
const (
	legacyMaxRead = 0x10000 + 2 + 0x7c
	legacyHeader  = 0x76 // size of the PSID v1 header
)

// LegacyMD5 returns the fingerprint of the Songlengths.txt era, before HVSC
// release 68. It hashes the C64 data, the init and play addresses and the
// song count (each little endian), one speed byte per subtune (60 for CIA
// timing, 0 for the vertical blank) and a final byte 2 for NTSC tunes. The
// data starts after the load address when the header leaves it at zero. It
// reports false when sid is not a PSID or RSID file.
func LegacyMD5(sid []byte) ([16]byte, bool) {
	if len(sid) < legacyHeader || (string(sid[:4]) != "PSID" && string(sid[:4]) != "RSID") {
		return [16]byte{}, false
	}
	rsid := sid[0] == 'R'
	version := binary.BigEndian.Uint16(sid[4:])
	offset := int(binary.BigEndian.Uint16(sid[6:]))
	if binary.BigEndian.Uint16(sid[8:]) == 0 {
		offset += 2
	}
	songs := int(binary.BigEndian.Uint16(sid[14:]))
	speed := binary.BigEndian.Uint32(sid[18:])
	if rsid {
		speed = ^uint32(0)
	}
	var flags byte
	if version >= 2 && len(sid) > 0x77 {
		flags = sid[0x77]
	}
	ntsc := flags&0x0c == 0x08
	psidSpecific := !rsid && flags&0x02 != 0

	data := sid[:min(len(sid), legacyMaxRead)]
	h := md5.New()
	if offset < len(data) {
		h.Write(data[offset:])
	}
	var buf [64]byte
	buf[0], buf[1], buf[2], buf[3], buf[4], buf[5] = sid[0x0b], sid[0x0a], sid[0x0d], sid[0x0c], sid[0x0f], sid[0x0e]
	n := 6
	for i := range songs {
		bit := min(i, 31)
		if psidSpecific {
			bit = i % 32
		}
		buf[n] = byte(speed >> bit & 1 * 60)
		if n++; n == len(buf) {
			h.Write(buf[:])
			n = 0
		}
	}
	if ntsc {
		buf[n] = 2
		n++
	}
	h.Write(buf[:n])
	var sum [16]byte
	h.Sum(sum[:0])
	return sum, true
}
