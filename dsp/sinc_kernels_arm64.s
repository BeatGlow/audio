//go:build !purego

#include "textflag.h"

// func dot2NEON(x, a, d *float32, n int, out *[2]float32)
// Dot products of x with a and with d; n is a positive multiple of four.
// Four accumulators keep FMLA latency off the critical path.
TEXT ·dot2NEON(SB), NOSPLIT, $0-40
	MOVD x+0(FP), R0
	MOVD a+8(FP), R1
	MOVD d+16(FP), R2
	MOVD n+24(FP), R3
	MOVD out+32(FP), R4
	VEOR V16.B16, V16.B16, V16.B16
	VEOR V17.B16, V17.B16, V17.B16
	VEOR V18.B16, V18.B16, V18.B16
	VEOR V19.B16, V19.B16, V19.B16
	LSR $3, R3, R5
	CBZ R5, dot_four

dot_eight:
	VLD1.P 32(R0), [V0.S4, V1.S4]
	VLD1.P 32(R1), [V2.S4, V3.S4]
	VLD1.P 32(R2), [V4.S4, V5.S4]
	VFMLA V2.S4, V0.S4, V16.S4
	VFMLA V3.S4, V1.S4, V17.S4
	VFMLA V4.S4, V0.S4, V18.S4
	VFMLA V5.S4, V1.S4, V19.S4
	SUBS $1, R5
	BNE dot_eight

dot_four:
	TBZ $2, R3, dot_sum
	VLD1.P 16(R0), [V0.S4]
	VLD1.P 16(R1), [V2.S4]
	VLD1.P 16(R2), [V4.S4]
	VFMLA V2.S4, V0.S4, V16.S4
	VFMLA V4.S4, V0.S4, V18.S4

dot_sum:
	VFADD V17.S4, V16.S4, V16.S4
	VFADD V19.S4, V18.S4, V18.S4
	VEXT $8, V16.B16, V16.B16, V1.B16
	VFADD V1.S4, V16.S4, V16.S4
	VEXT $8, V18.B16, V18.B16, V3.B16
	VFADD V3.S4, V18.S4, V18.S4
	VEXT $4, V16.B16, V16.B16, V1.B16
	VFADD V1.S4, V16.S4, V16.S4
	VEXT $4, V18.B16, V18.B16, V3.B16
	VFADD V3.S4, V18.S4, V18.S4
	VMOV V16.S[0], R6
	VMOV V18.S[0], R7
	MOVW R6, (R4)
	MOVW R7, 4(R4)
	RET
