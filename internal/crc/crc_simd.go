//go:build (amd64 || arm64) && !purego

package crc

import (
	"encoding/binary"

	"github.com/BeatGlow/audio/internal/cpu"
)

// Below this size, scalar tables avoid the fixed cost of reducing the folded accumulator.
const minFoldBytes = 64

// The low and high lane constants are x^128 and x^192 modulo each
// polynomial, respectively. All inputs use MSB-first wire order.
var (
	flacFoldConstants = [2]uint64{0x0106, 0x1666}
	oggFoldConstants  = [2]uint64{0xe8a45605, 0xc5b9cd4c}
)

func checksum16(p []byte) uint16 {
	if !cpu.HasCRC16Fold() || len(p) < minFoldBytes {
		return checksum16Go(p)
	}
	var folded [2*blockBytes - 1]byte
	return checksum16Go(foldedTail(&folded, p, &flacFoldConstants))
}

func checksumOgg(p []byte) uint32 {
	if !cpu.HasCRC16Fold() || len(p) < minFoldBytes {
		return checksumOggGo(p)
	}
	var folded [2*blockBytes - 1]byte
	return checksumOggGo(foldedTail(&folded, p, &oggFoldConstants))
}

//go:noescape
func crcFoldBlocks(acc *[2]uint64, p []byte, constants *[2]uint64)

// foldedTail replaces the full input blocks with a congruent 128-bit
// accumulator and copies the remaining bytes unchanged for scalar reduction.
func foldedTail(dst *[2*blockBytes - 1]byte, p []byte, constants *[2]uint64) []byte {
	full := len(p) &^ (blockBytes - 1)
	var acc [2]uint64
	crcFoldBlocks(&acc, p[:full], constants)
	binary.BigEndian.PutUint64(dst[:8], acc[0])
	binary.BigEndian.PutUint64(dst[8:blockBytes], acc[1])
	n := blockBytes + copy(dst[blockBytes:], p[full:])
	return dst[:n]
}
