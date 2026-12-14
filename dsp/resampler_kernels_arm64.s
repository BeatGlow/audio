//go:build !purego

#include "textflag.h"

// The coefficients are float32 and widen to float64 with FCVTL and FCVTL2,
// which the Go assembler lacks, so they are written as WORD encodings.

// func dotNEON(x *float64, w *float32, n int, out *float64)
// Dot product of x and w; n is a positive multiple of four.
TEXT ·dotNEON(SB), NOSPLIT, $0-32
	MOVD x+0(FP), R0
	MOVD w+8(FP), R1
	MOVD n+16(FP), R2
	MOVD out+24(FP), R3
	VEOR V16.B16, V16.B16, V16.B16
	VEOR V17.B16, V17.B16, V17.B16
	VEOR V18.B16, V18.B16, V18.B16
	VEOR V19.B16, V19.B16, V19.B16
	LSR $3, R2, R4
	CBZ R4, d1_four

d1_eight:
	VLD1.P 32(R1), [V4.S4, V5.S4]
	VLD1.P 64(R0), [V0.D2, V1.D2, V2.D2, V3.D2]
	WORD $0x0E617886 // FCVTL V6.2D, V4.2S
	WORD $0x4E617887 // FCVTL2 V7.2D, V4.4S
	WORD $0x0E6178AA // FCVTL V10.2D, V5.2S
	WORD $0x4E6178AB // FCVTL2 V11.2D, V5.4S
	VFMLA V6.D2, V0.D2, V16.D2
	VFMLA V7.D2, V1.D2, V17.D2
	VFMLA V10.D2, V2.D2, V18.D2
	VFMLA V11.D2, V3.D2, V19.D2
	SUBS $1, R4
	BNE d1_eight

d1_four:
	TBZ $2, R2, d1_sum
	VLD1.P 16(R1), [V4.S4]
	VLD1.P 32(R0), [V0.D2, V1.D2]
	WORD $0x0E617886 // FCVTL V6.2D, V4.2S
	WORD $0x4E617887 // FCVTL2 V7.2D, V4.4S
	VFMLA V6.D2, V0.D2, V16.D2
	VFMLA V7.D2, V1.D2, V17.D2

d1_sum:
	VFADD V17.D2, V16.D2, V16.D2
	VFADD V19.D2, V18.D2, V18.D2
	VFADD V18.D2, V16.D2, V16.D2
	VEXT $8, V16.B16, V16.B16, V1.B16
	VFADD V1.D2, V16.D2, V16.D2
	VMOV V16.D[0], R5
	MOVD R5, (R3)
	RET

// func dot2NEON64(x, y *float64, w, next *float32, n int, out *[2]float64)
// Dot products of x and of y with w; n is a positive multiple of four.
// Each channel keeps four accumulators, so FMLA latency stays off the
// critical path and each coefficient is loaded and widened once. The loop
// prefetches the row at next, which the following output reads, so the
// table streams from memory while the current row is computed.
TEXT ·dot2NEON64(SB), NOSPLIT, $0-48
	MOVD x+0(FP), R0
	MOVD y+8(FP), R1
	MOVD w+16(FP), R2
	MOVD next+24(FP), R8
	MOVD n+32(FP), R3
	MOVD out+40(FP), R4
	VEOR V16.B16, V16.B16, V16.B16
	VEOR V17.B16, V17.B16, V17.B16
	VEOR V18.B16, V18.B16, V18.B16
	VEOR V19.B16, V19.B16, V19.B16
	VEOR V20.B16, V20.B16, V20.B16
	VEOR V21.B16, V21.B16, V21.B16
	VEOR V22.B16, V22.B16, V22.B16
	VEOR V23.B16, V23.B16, V23.B16
	LSR $3, R3, R5
	CBZ R5, d2_four

d2_eight:
	PRFM (R8), PLDL1KEEP
	ADD $32, R8
	VLD1.P 32(R2), [V4.S4, V5.S4]
	VLD1.P 64(R0), [V0.D2, V1.D2, V2.D2, V3.D2]
	VLD1.P 64(R1), [V12.D2, V13.D2, V14.D2, V15.D2]
	WORD $0x0E617886 // FCVTL V6.2D, V4.2S
	WORD $0x4E617887 // FCVTL2 V7.2D, V4.4S
	WORD $0x0E6178AA // FCVTL V10.2D, V5.2S
	WORD $0x4E6178AB // FCVTL2 V11.2D, V5.4S
	VFMLA V6.D2, V0.D2, V16.D2
	VFMLA V7.D2, V1.D2, V17.D2
	VFMLA V10.D2, V2.D2, V18.D2
	VFMLA V11.D2, V3.D2, V19.D2
	VFMLA V6.D2, V12.D2, V20.D2
	VFMLA V7.D2, V13.D2, V21.D2
	VFMLA V10.D2, V14.D2, V22.D2
	VFMLA V11.D2, V15.D2, V23.D2
	SUBS $1, R5
	BNE d2_eight

d2_four:
	TBZ $2, R3, d2_sum
	VLD1.P 16(R2), [V4.S4]
	VLD1.P 32(R0), [V0.D2, V1.D2]
	VLD1.P 32(R1), [V12.D2, V13.D2]
	WORD $0x0E617886 // FCVTL V6.2D, V4.2S
	WORD $0x4E617887 // FCVTL2 V7.2D, V4.4S
	VFMLA V6.D2, V0.D2, V16.D2
	VFMLA V7.D2, V1.D2, V17.D2
	VFMLA V6.D2, V12.D2, V20.D2
	VFMLA V7.D2, V13.D2, V21.D2

d2_sum:
	VFADD V17.D2, V16.D2, V16.D2
	VFADD V19.D2, V18.D2, V18.D2
	VFADD V18.D2, V16.D2, V16.D2
	VFADD V21.D2, V20.D2, V20.D2
	VFADD V23.D2, V22.D2, V22.D2
	VFADD V22.D2, V20.D2, V20.D2
	VEXT $8, V16.B16, V16.B16, V1.B16
	VFADD V1.D2, V16.D2, V16.D2
	VEXT $8, V20.B16, V20.B16, V13.B16
	VFADD V13.D2, V20.D2, V20.D2
	VMOV V16.D[0], R6
	VMOV V20.D[0], R7
	MOVD R6, (R4)
	MOVD R7, 8(R4)
	RET
