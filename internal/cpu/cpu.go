// Package cpu reports the SIMD features available to BeatGlow's codec kernels.
package cpu

import (
	"os"
	"strings"

	"golang.org/x/sys/cpu"
)

type features struct {
	avx2, ssse3, neon          bool
	crc16PCLMULQDQ, crc16PMULL bool
}

var enabled = detect(os.Getenv("SIMD_DISABLE"))

// HasAVX2 reports whether AVX2 is available and enabled.
func HasAVX2() bool { return enabled.avx2 }

// HasSSSE3 reports whether SSSE3 is available and enabled.
func HasSSSE3() bool { return enabled.ssse3 }

// HasNEON reports whether NEON is available and enabled.
func HasNEON() bool { return enabled.neon }

// HasCRC16Fold reports whether the instructions for FLAC CRC-16 folding are
// available and enabled. The x86 kernel uses SSSE3 for byte shuffles and SSE4.1
// to move accumulator halves in addition to PCLMULQDQ for multiplication.
func HasCRC16Fold() bool { return enabled.crc16PCLMULQDQ || enabled.crc16PMULL }

func detect(disabled string) features {
	available := features{
		avx2:           cpu.X86.HasAVX2,
		ssse3:          cpu.X86.HasSSSE3,
		neon:           cpu.ARM64.HasASIMD,
		crc16PCLMULQDQ: cpu.X86.HasPCLMULQDQ && cpu.X86.HasSSSE3 && cpu.X86.HasSSE41,
		crc16PMULL:     cpu.ARM64.HasPMULL,
	}
	for token := range strings.SplitSeq(disabled, ",") {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "all":
			return features{}
		case "sse3", "ssse3":
			available.ssse3 = false
			available.avx2 = false
			available.crc16PCLMULQDQ = false
		case "sse41":
			available.avx2 = false
			available.crc16PCLMULQDQ = false
		case "sse42", "avx", "avx2":
			available.avx2 = false
		case "pclmulqdq":
			available.crc16PCLMULQDQ = false
		case "neon":
			available.neon = false
			available.crc16PMULL = false
		case "pmull":
			available.crc16PMULL = false
		}
	}
	return available
}
