//go:build !purego

#include "textflag.h"

// Shuffle masks for 24-bit samples. Each 32-bit lane takes three source
// bytes into its upper three bytes and zero in the lowest byte, and an
// arithmetic shift right by eight then sign-extends the sample.
DATA unpack24LEMask<>+0(SB)/8, $0x05040380_02010080
DATA unpack24LEMask<>+8(SB)/8, $0x0b0a0980_08070680
GLOBL unpack24LEMask<>(SB), RODATA|NOPTR, $16

DATA unpack24BEMask<>+0(SB)/8, $0x03040580_00010280
DATA unpack24BEMask<>+8(SB)/8, $0x090a0b80_06070880
GLOBL unpack24BEMask<>(SB), RODATA|NOPTR, $16

// func unpack24LESSSE3(dst *int32, src *byte, n int)
//
// n is a multiple of 16. Each load reads 16 bytes and uses 12, so the caller
// leaves four bytes after the last sample.
TEXT ·unpack24LESSSE3(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVOU unpack24LEMask<>(SB), X7
unpack24le_loop:
	MOVOU 0(SI), X0
	MOVOU 12(SI), X1
	MOVOU 24(SI), X2
	MOVOU 36(SI), X3
	PSHUFB X7, X0
	PSHUFB X7, X1
	PSHUFB X7, X2
	PSHUFB X7, X3
	PSRAL $8, X0
	PSRAL $8, X1
	PSRAL $8, X2
	PSRAL $8, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 16(DI)
	MOVOU X2, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $48, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE unpack24le_loop
	RET

// func unpack24BESSSE3(dst *int32, src *byte, n int)
TEXT ·unpack24BESSSE3(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVOU unpack24BEMask<>(SB), X7
unpack24be_loop:
	MOVOU 0(SI), X0
	MOVOU 12(SI), X1
	MOVOU 24(SI), X2
	MOVOU 36(SI), X3
	PSHUFB X7, X0
	PSHUFB X7, X1
	PSHUFB X7, X2
	PSHUFB X7, X3
	PSRAL $8, X0
	PSRAL $8, X1
	PSRAL $8, X2
	PSRAL $8, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 16(DI)
	MOVOU X2, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $48, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE unpack24be_loop
	RET
