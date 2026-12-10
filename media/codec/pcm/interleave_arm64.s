//go:build !purego

#include "textflag.h"

// func deinterleave2NEON(left, right, src *int32, n int)
//
// n is the number of pairs and a multiple of 16.
TEXT ·deinterleave2NEON(SB), NOSPLIT, $0-32
	MOVD left+0(FP), R0
	MOVD right+8(FP), R1
	MOVD src+16(FP), R2
	MOVD n+24(FP), R3
deint2_loop:
	VLD2.P 32(R2), [V0.S4, V1.S4]
	VLD2.P 32(R2), [V2.S4, V3.S4]
	VLD2.P 32(R2), [V4.S4, V5.S4]
	VLD2.P 32(R2), [V6.S4, V7.S4]
	VST1.P [V0.S4], 16(R0)
	VST1.P [V2.S4], 16(R0)
	VST1.P [V4.S4], 16(R0)
	VST1.P [V6.S4], 16(R0)
	VST1.P [V1.S4], 16(R1)
	VST1.P [V3.S4], 16(R1)
	VST1.P [V5.S4], 16(R1)
	VST1.P [V7.S4], 16(R1)
	SUBS $16, R3
	BNE deint2_loop
	RET

// func interleave2NEON(dst, left, right *int32, n int)
//
// n is the number of pairs and a multiple of 16.
TEXT ·interleave2NEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD left+8(FP), R1
	MOVD right+16(FP), R2
	MOVD n+24(FP), R3
int2_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P 64(R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	VZIP1 V4.S4, V0.S4, V8.S4
	VZIP2 V4.S4, V0.S4, V9.S4
	VZIP1 V5.S4, V1.S4, V10.S4
	VZIP2 V5.S4, V1.S4, V11.S4
	VZIP1 V6.S4, V2.S4, V12.S4
	VZIP2 V6.S4, V2.S4, V13.S4
	VZIP1 V7.S4, V3.S4, V14.S4
	VZIP2 V7.S4, V3.S4, V15.S4
	VST1.P [V8.S4, V9.S4, V10.S4, V11.S4], 64(R0)
	VST1.P [V12.S4, V13.S4, V14.S4, V15.S4], 64(R0)
	SUBS $16, R3
	BNE int2_loop
	RET

// func gather32ARM64(dst, src *int32, stride, n int)
//
// dst[i] = src[i*stride] for i < n. n is a multiple of 8. The strided loads
// are scalar, unrolled eight times with register offsets.
TEXT ·gather32ARM64(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD stride+16(FP), R2
	MOVD n+24(FP), R3
	LSL $2, R2, R2
	ADD R2, R2, R4
	ADD R4, R2, R5
	LSL $2, R2, R6
	ADD R6, R2, R7
	ADD R6, R4, R8
	ADD R6, R5, R9
	LSL $3, R2, R10
gather_loop:
	MOVWU (R1), R11
	MOVWU (R1)(R2), R12
	MOVWU (R1)(R4), R13
	MOVWU (R1)(R5), R14
	MOVWU (R1)(R6), R15
	MOVWU (R1)(R7), R16
	MOVWU (R1)(R8), R17
	MOVWU (R1)(R9), R19
	ADD R10, R1
	STPW (R11, R12), 0(R0)
	STPW (R13, R14), 8(R0)
	STPW (R15, R16), 16(R0)
	STPW (R17, R19), 24(R0)
	ADD $32, R0
	SUBS $8, R3
	BNE gather_loop
	RET

// func scatter32ARM64(dst, src *int32, stride, n int)
//
// dst[i*stride] = src[i] for i < n. n is a multiple of 8.
TEXT ·scatter32ARM64(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD stride+16(FP), R2
	MOVD n+24(FP), R3
	LSL $2, R2, R2
	ADD R2, R2, R4
	ADD R4, R2, R5
	LSL $2, R2, R6
	ADD R6, R2, R7
	ADD R6, R4, R8
	ADD R6, R5, R9
	LSL $3, R2, R10
scatter_loop:
	LDPW 0(R1), (R11, R12)
	LDPW 8(R1), (R13, R14)
	LDPW 16(R1), (R15, R16)
	LDPW 24(R1), (R17, R19)
	ADD $32, R1
	MOVW R11, (R0)
	MOVW R12, (R0)(R2)
	MOVW R13, (R0)(R4)
	MOVW R14, (R0)(R5)
	MOVW R15, (R0)(R6)
	MOVW R16, (R0)(R7)
	MOVW R17, (R0)(R8)
	MOVW R19, (R0)(R9)
	ADD R10, R0
	SUBS $8, R3
	BNE scatter_loop
	RET
