package crc_test

import (
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio/internal/crc"
)

func TestFrameChecksumMatchesFLACPolynomial(t *testing.T) {
	const check = 0xfee8
	if got := crc.Checksum16([]byte("123456789")); got != check {
		t.Fatalf("standard CRC-16 check: got %#04x, want %#04x", got, check)
	}

	// Start at an unaligned address and exercise scalar-sized input, the
	// SIMD fold boundary, complete blocks, leftover bytes, and FLAC-sized data.
	random := rand.New(rand.NewPCG(41, 19))
	var data [4098]byte
	for i := range data {
		data[i] = byte(random.Uint32())
	}
	for _, size := range []int{0, 15, 16, 17, 63, 64, 65, 79, 80, 4096, 4097} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			payload := data[1 : size+1]
			if got, want := crc.Checksum16(payload), referenceFrameChecksum(payload); got != want {
				t.Fatalf("got %#04x, want %#04x", got, want)
			}
		})
	}
}

func referenceFrameChecksum(p []byte) uint16 {
	var checksum uint16
	for _, b := range p {
		checksum ^= uint16(b) << 8
		for range 8 {
			if checksum&0x8000 != 0 {
				checksum = checksum<<1 ^ 0x8005
			} else {
				checksum <<= 1
			}
		}
	}
	return checksum
}
