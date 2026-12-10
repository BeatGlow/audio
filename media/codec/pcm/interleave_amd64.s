//go:build !purego

#include "textflag.h"

// func deinterleave2SSE2(left, right, src *int32, n int)
//
// n is the number of pairs and a multiple of 16.
TEXT ·deinterleave2SSE2(SB), NOSPLIT, $0-32
	MOVQ left+0(FP), DI
	MOVQ right+8(FP), DX
	MOVQ src+16(FP), SI
	MOVQ n+24(FP), CX
deint2_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X3
	MOVOU 48(SI), X4
	MOVO X0, X2
	MOVO X3, X5
	SHUFPS $0x88, X1, X0
	SHUFPS $0xdd, X1, X2
	SHUFPS $0x88, X4, X3
	SHUFPS $0xdd, X4, X5
	MOVOU X0, 0(DI)
	MOVOU X2, 0(DX)
	MOVOU X3, 16(DI)
	MOVOU X5, 16(DX)
	ADDQ $64, SI
	ADDQ $32, DI
	ADDQ $32, DX
	SUBQ $8, CX
	JNE deint2_loop
	RET

// func interleave2SSE2(dst, left, right *int32, n int)
//
// n is the number of pairs and a multiple of 16.
TEXT ·interleave2SSE2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ left+8(FP), SI
	MOVQ right+16(FP), DX
	MOVQ n+24(FP), CX
int2_loop:
	MOVOU 0(SI), X0
	MOVOU 0(DX), X1
	MOVOU 16(SI), X3
	MOVOU 16(DX), X4
	MOVO X0, X2
	MOVO X3, X5
	PUNPCKLLQ X1, X0
	PUNPCKHLQ X1, X2
	PUNPCKLLQ X4, X3
	PUNPCKHLQ X4, X5
	MOVOU X0, 0(DI)
	MOVOU X2, 16(DI)
	MOVOU X3, 32(DI)
	MOVOU X5, 48(DI)
	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $64, DI
	SUBQ $8, CX
	JNE int2_loop
	RET

// func gather32AMD64(dst, src *int32, stride, n int)
//
// dst[i] = src[i*stride] for i < n. n is a multiple of 4.
TEXT ·gather32AMD64(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ stride+16(FP), BX
	MOVQ n+24(FP), CX
	SHLQ $2, BX
	LEAQ (BX)(BX*1), R8
	LEAQ (R8)(BX*1), R9
	LEAQ (BX*4), R10
gather_loop:
	MOVL 0(SI), AX
	MOVL (SI)(BX*1), DX
	MOVL (SI)(R8*1), R11
	MOVL (SI)(R9*1), R12
	MOVL AX, 0(DI)
	MOVL DX, 4(DI)
	MOVL R11, 8(DI)
	MOVL R12, 12(DI)
	ADDQ R10, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JNE gather_loop
	RET

// func scatter32AMD64(dst, src *int32, stride, n int)
//
// dst[i*stride] = src[i] for i < n. n is a multiple of 4.
TEXT ·scatter32AMD64(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ stride+16(FP), BX
	MOVQ n+24(FP), CX
	SHLQ $2, BX
	LEAQ (BX)(BX*1), R8
	LEAQ (R8)(BX*1), R9
	LEAQ (BX*4), R10
scatter_loop:
	MOVL 0(SI), AX
	MOVL 4(SI), DX
	MOVL 8(SI), R11
	MOVL 12(SI), R12
	MOVL AX, 0(DI)
	MOVL DX, (DI)(BX*1)
	MOVL R11, (DI)(R8*1)
	MOVL R12, (DI)(R9*1)
	ADDQ $16, SI
	ADDQ R10, DI
	SUBQ $4, CX
	JNE scatter_loop
	RET
