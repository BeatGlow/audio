//go:build (amd64 || arm64) && !purego

package crc

import (
	"encoding/binary"

	"github.com/BeatGlow/audio/internal/cpu"
)

// Below this size, slice-by-16 avoids the fixed cost of reducing the folded accumulator.
const minFoldBytes = 64

func checksum16(p []byte) uint16 {
	if !cpu.HasCRC16Fold() || len(p) < minFoldBytes {
		return checksum16Go(p)
	}
	full := len(p) &^ (blockBytes - 1)
	var acc [2]uint64
	crc16FoldBlocks(&acc, p[:full])
	return checksum16FromAcc(acc[0], acc[1], p[full:])
}

//go:noescape
func crc16FoldBlocks(acc *[2]uint64, p []byte)

// checksum16FromAcc finishes a folded accumulator. After the fold loop, the
// 128-bit accumulator (accHi:accLo, most-significant byte first) is congruent
// to the already-processed prefix modulo the CRC polynomial, so the final CRC
// is the scalar CRC-16 of the accumulator's 16 bytes followed by the unfolded
// tail (fewer than 16 bytes). The fixed 31-byte stack buffer keeps it
// allocation-free.
func checksum16FromAcc(accHi, accLo uint64, tail []byte) uint16 {
	var b [2*blockBytes - 1]byte // 16 accumulator bytes + at most 15 tail bytes
	binary.BigEndian.PutUint64(b[0:8], accHi)
	binary.BigEndian.PutUint64(b[8:blockBytes], accLo)
	n := blockBytes + copy(b[blockBytes:], tail)
	return checksum16Go(b[:n])
}
