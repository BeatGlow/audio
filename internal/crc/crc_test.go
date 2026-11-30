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

// FLAC frames may span reader refills. Each trailing range must extend the
// checksum from its preceding bytes.
func TestFrameChecksumAcrossRefills(t *testing.T) {
	random := rand.New(rand.NewPCG(73, 42))
	var data [12301]byte
	for index := range data {
		data[index] = byte(random.Uint32())
	}
	want := referenceFrameChecksum(data[:])
	for _, chunkSize := range []int{15, 16, 63, 64, 65, 4095, 4096, 4097} {
		t.Run(strconv.Itoa(chunkSize), func(t *testing.T) {
			var got uint16
			for offset := 0; offset < len(data); offset += chunkSize {
				got = crc.Update16(got, data[offset:min(offset+chunkSize, len(data))])
			}
			if got != want {
				t.Fatalf("incremental CRC = %#04x, want %#04x", got, want)
			}
		})
	}
}

// An Ogg reader rejects pages when the checksum disagrees with the wire polynomial.
func TestPageChecksumMatchesOggPolynomial(t *testing.T) {
	random := rand.New(rand.NewPCG(11, 37))
	var data [65308]byte // Maximum Ogg page plus one byte for an unaligned start.
	for i := range data {
		data[i] = byte(random.Uint32())
	}
	for _, size := range []int{0, 7, 8, 15, 16, 17, 63, 64, 65, 79, 80, 4096, 4097, 65307} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			page := data[1 : size+1]
			var want uint32
			for _, b := range page {
				want ^= uint32(b) << 24
				for range 8 {
					if want&0x80000000 != 0 {
						want = want<<1 ^ 0x04c11db7
					} else {
						want <<= 1
					}
				}
			}
			if got := crc.ChecksumOgg(page); got != want {
				t.Fatalf("page CRC = %#08x, want %#08x", got, want)
			}
		})
	}
}
