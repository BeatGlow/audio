//go:build !purego

#include "textflag.h"

// Byte reversal of each 32-bit lane.
DATA bswap32Mask<>+0(SB)/8, $0x0405060700010203
DATA bswap32Mask<>+8(SB)/8, $0x0c0d0e0f08090a0b
GLOBL bswap32Mask<>(SB), RODATA|NOPTR, $16

// func unpack16LESSE2(dst *int32, src *byte, n int)
//
// n is a multiple of 16. Each word is doubled into a 32-bit lane and an
// arithmetic shift right by 16 sign-extends it.
TEXT ·unpack16LESSE2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
unpack16le_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVO X0, X2
	MOVO X1, X3
	PUNPCKLWL X0, X0
	PUNPCKHWL X2, X2
	PUNPCKLWL X1, X1
	PUNPCKHWL X3, X3
	PSRAL $16, X0
	PSRAL $16, X2
	PSRAL $16, X1
	PSRAL $16, X3
	MOVOU X0, 0(DI)
	MOVOU X2, 16(DI)
	MOVOU X1, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $32, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE unpack16le_loop
	RET

// func unpack16BESSE2(dst *int32, src *byte, n int)
TEXT ·unpack16BESSE2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
unpack16be_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVO X0, X4
	MOVO X1, X5
	PSLLW $8, X0
	PSRLW $8, X4
	PSLLW $8, X1
	PSRLW $8, X5
	POR X4, X0
	POR X5, X1
	MOVO X0, X2
	MOVO X1, X3
	PUNPCKLWL X0, X0
	PUNPCKHWL X2, X2
	PUNPCKLWL X1, X1
	PUNPCKHWL X3, X3
	PSRAL $16, X0
	PSRAL $16, X2
	PSRAL $16, X1
	PSRAL $16, X3
	MOVOU X0, 0(DI)
	MOVOU X2, 16(DI)
	MOVOU X1, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $32, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE unpack16be_loop
	RET

// func unpack32BESSSE3(dst *int32, src *byte, n int)
TEXT ·unpack32BESSSE3(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVOU bswap32Mask<>(SB), X7
unpack32be_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSHUFB X7, X0
	PSHUFB X7, X1
	PSHUFB X7, X2
	PSHUFB X7, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 16(DI)
	MOVOU X2, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $64, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE unpack32be_loop
	RET
