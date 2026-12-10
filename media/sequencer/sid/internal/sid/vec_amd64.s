//go:build !purego

#include "textflag.h"

// Lane j of an accumulator vector holds a+(j+1)*f. The vectors keep the
// full 32 bits, which is consistent modulo 2^24, and the shifts pick the
// bits that matter. All values packed with PACKSSLW are below 2^15.

// func genSawtoothVec(dst *uint16, n int, a, f uint32)
TEXT ·genSawtoothVec(SB), NOSPLIT, $16-24
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVL a+16(FP), AX
	MOVL f+20(FP), BX
	ADDL BX, AX
	MOVL AX, 0(SP)
	ADDL BX, AX
	MOVL AX, 4(SP)
	ADDL BX, AX
	MOVL AX, 8(SP)
	ADDL BX, AX
	MOVL AX, 12(SP)
	MOVOU 0(SP), X0
	MOVL BX, DX
	SHLL $2, DX
	MOVL DX, X2
	PSHUFD $0, X2, X2
	MOVOU X0, X1
	PADDL X2, X1
	SHLL $1, DX
	MOVL DX, X3
	PSHUFD $0, X3, X3

saw_loop:
	MOVOU X0, X4
	MOVOU X1, X5
	PSLLL $8, X4
	PSLLL $8, X5
	PSRLL $20, X4
	PSRLL $20, X5
	PACKSSLW X5, X4
	MOVOU X4, (DI)
	ADDQ $16, DI
	PADDL X3, X0
	PADDL X3, X1
	SUBQ $8, CX
	JNZ saw_loop
	RET

// func genPulseVec(dst *uint16, n int, a, f, pw uint32)
TEXT ·genPulseVec(SB), NOSPLIT, $16-28
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVL a+16(FP), AX
	MOVL f+20(FP), BX
	MOVL pw+24(FP), SI
	ADDL BX, AX
	MOVL AX, 0(SP)
	ADDL BX, AX
	MOVL AX, 4(SP)
	ADDL BX, AX
	MOVL AX, 8(SP)
	ADDL BX, AX
	MOVL AX, 12(SP)
	MOVOU 0(SP), X0
	MOVL BX, DX
	SHLL $2, DX
	MOVL DX, X2
	PSHUFD $0, X2, X2
	MOVOU X0, X1
	PADDL X2, X1
	SHLL $1, DX
	MOVL DX, X3
	PSHUFD $0, X3, X3
	MOVL SI, X7
	PSHUFD $0, X7, X7
	MOVL $0x0fff0fff, DX
	MOVL DX, X6
	PSHUFD $0, X6, X6

pulse_loop:
	MOVOU X0, X4
	MOVOU X1, X5
	PSLLL $8, X4
	PSLLL $8, X5
	PSRLL $20, X4
	PSRLL $20, X5
	MOVOU X7, X8
	MOVOU X7, X9
	PCMPGTL X4, X8
	PCMPGTL X5, X9
	PACKSSLW X9, X8
	PANDN X6, X8
	MOVOU X8, (DI)
	ADDQ $16, DI
	PADDL X3, X0
	PADDL X3, X1
	SUBQ $8, CX
	JNZ pulse_loop
	RET

// func genTriangleVec(dst *uint16, n int, a, f, r, rf uint32)
// The triangle is (a>>11)&0xffe, inverted when bit 23 of a^r is set.
TEXT ·genTriangleVec(SB), NOSPLIT, $16-32
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVL a+16(FP), AX
	MOVL f+20(FP), BX
	MOVL r+24(FP), R8
	MOVL rf+28(FP), R9
	ADDL BX, AX
	MOVL AX, 0(SP)
	ADDL BX, AX
	MOVL AX, 4(SP)
	ADDL BX, AX
	MOVL AX, 8(SP)
	ADDL BX, AX
	MOVL AX, 12(SP)
	MOVOU 0(SP), X0
	MOVL BX, DX
	SHLL $2, DX
	MOVL DX, X2
	PSHUFD $0, X2, X2
	MOVOU X0, X1
	PADDL X2, X1
	SHLL $1, DX
	MOVL DX, X3
	PSHUFD $0, X3, X3
	MOVL $0xffe, DX
	MOVL DX, X6
	PSHUFD $0, X6, X6
	// The ring source accumulators, zero without ring modulation.
	ADDL R9, R8
	MOVL R8, 0(SP)
	ADDL R9, R8
	MOVL R8, 4(SP)
	ADDL R9, R8
	MOVL R8, 8(SP)
	ADDL R9, R8
	MOVL R8, 12(SP)
	MOVOU 0(SP), X8
	MOVL R9, DX
	SHLL $2, DX
	MOVL DX, X2
	PSHUFD $0, X2, X2
	MOVOU X8, X9
	PADDL X2, X9
	SHLL $1, DX
	MOVL DX, X10
	PSHUFD $0, X10, X10

tri_loop:
	MOVOU X0, X4
	MOVOU X1, X5
	PXOR X8, X4
	PXOR X9, X5
	PSLLL $8, X4
	PSLLL $8, X5
	PSRAL $31, X4
	PSRAL $31, X5
	MOVOU X0, X11
	MOVOU X1, X12
	PSRLL $11, X11
	PSRLL $11, X12
	PXOR X11, X4
	PXOR X12, X5
	PAND X6, X4
	PAND X6, X5
	PACKSSLW X5, X4
	MOVOU X4, (DI)
	ADDQ $16, DI
	PADDL X3, X0
	PADDL X3, X1
	PADDL X10, X8
	PADDL X10, X9
	SUBQ $8, CX
	JNZ tri_loop
	RET

// func mixVec(out *int32, w0, w1, w2 *uint16, e0, e1, e2 *uint8, n int, vol uint32)
// The envelopes are scaled by the volume first (at most 255*15), so the
// sum of the three products, at most 23.5M in magnitude, fits 32 bits and
// the volume needs no 32-bit multiply.
TEXT ·mixVec(SB), NOSPLIT, $0-68
	MOVQ out+0(FP), DI
	MOVQ w0+8(FP), R8
	MOVQ w1+16(FP), R9
	MOVQ w2+24(FP), R10
	MOVQ e0+32(FP), R11
	MOVQ e1+40(FP), R12
	MOVQ e2+48(FP), R13
	MOVQ n+56(FP), CX
	MOVL vol+64(FP), AX
	MOVL AX, X15
	PSHUFLW $0, X15, X15
	PSHUFD $0, X15, X15
	MOVL $0x08000800, AX
	MOVL AX, X14
	PSHUFD $0, X14, X14
	PXOR X13, X13

mix_loop:
	MOVOU (R8), X0
	MOVOU (R9), X1
	MOVOU (R10), X2
	MOVQ (R11), X3
	MOVQ (R12), X4
	MOVQ (R13), X5
	PSUBW X14, X0
	PSUBW X14, X1
	PSUBW X14, X2
	PUNPCKLBW X13, X3
	PUNPCKLBW X13, X4
	PUNPCKLBW X13, X5
	PMULLW X15, X3
	PMULLW X15, X4
	PMULLW X15, X5
	// voices 1 and 2: interleave samples, one PMADDWD adds both products
	MOVOU X0, X6
	PUNPCKLWL X1, X6
	PUNPCKHWL X1, X0
	MOVOU X3, X7
	PUNPCKLWL X4, X7
	PUNPCKHWL X4, X3
	PMADDWL X7, X6
	PMADDWL X3, X0
	// voice 3 against zero
	MOVOU X2, X8
	PUNPCKLWL X13, X8
	PUNPCKHWL X13, X2
	MOVOU X5, X9
	PUNPCKLWL X13, X9
	PUNPCKHWL X13, X5
	PMADDWL X9, X8
	PMADDWL X5, X2
	PADDL X8, X6
	PADDL X2, X0
	PSRAL $10, X6
	PSRAL $10, X0
	MOVOU X6, (DI)
	MOVOU X0, 16(DI)
	ADDQ $32, DI
	ADDQ $16, R8
	ADDQ $16, R9
	ADDQ $16, R10
	ADDQ $8, R11
	ADDQ $8, R12
	ADDQ $8, R13
	SUBQ $8, CX
	JNZ mix_loop
	RET

// func fill8Vec(dst *uint8, n int, x uint8)
TEXT ·fill8Vec(SB), NOSPLIT, $0-17
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVBLZX x+16(FP), AX
	IMULL $0x01010101, AX
	MOVL AX, X0
	PSHUFD $0, X0, X0

fill8_loop:
	MOVOU X0, (DI)
	MOVOU X0, 16(DI)
	ADDQ $32, DI
	SUBQ $32, CX
	JNZ fill8_loop
	RET

// func fill16Vec(dst *uint16, n int, x uint16)
TEXT ·fill16Vec(SB), NOSPLIT, $0-18
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVWLZX x+16(FP), AX
	IMULL $0x00010001, AX
	MOVL AX, X0
	PSHUFD $0, X0, X0

fill16_loop:
	MOVOU X0, (DI)
	MOVOU X0, 16(DI)
	ADDQ $32, DI
	SUBQ $16, CX
	JNZ fill16_loop
	RET
