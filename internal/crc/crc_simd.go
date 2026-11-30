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

func update16Block(seed uint16, p []byte) uint16 {
	if !cpu.HasCRC16Fold() || len(p) < minFoldBytes {
		return update16Go(seed, p)
	}
	// The scalar reduction appends 16 zero bits. Undo that shift on the
	// seed before injecting it into the pre-reduction accumulator.
	if seed != 0 {
		for range 16 {
			seed = seed>>1 ^ (uint16(0)-(seed&1))&0xc002
		}
	}
	var folded [2*blockBytes - 1]byte
	return update16Go(0, foldedTail(&folded, p, &flacFoldConstants, uint64(seed)))
}

func checksumOgg(p []byte) uint32 {
	if !cpu.HasCRC16Fold() || len(p) < minFoldBytes {
		return checksumOggGo(p)
	}
	var folded [2*blockBytes - 1]byte
	return checksumOggGo(foldedTail(&folded, p, &oggFoldConstants, 0))
}

//go:noescape
func crcFoldBlocks(acc *[2]uint64, p []byte, constants *[2]uint64)

// foldedTail replaces the full input blocks with a congruent 128-bit
// accumulator and copies the remaining bytes unchanged for scalar reduction.
func foldedTail(dst *[2*blockBytes - 1]byte, p []byte, constants *[2]uint64, initial uint64) []byte {
	full := len(p) &^ (blockBytes - 1)
	acc := [2]uint64{0, initial}
	crcFoldBlocks(&acc, p[:full], constants)
	binary.BigEndian.PutUint64(dst[:8], acc[0])
	binary.BigEndian.PutUint64(dst[8:blockBytes], acc[1])
	n := blockBytes + copy(dst[blockBytes:], p[full:])
	return dst[:n]
}
