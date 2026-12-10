//go:build !purego

#include "textflag.h"

// Byte reversal of each 32-bit lane.
DATA bswap32Mask<>+0(SB)/8, $0x0405060700010203
DATA bswap32Mask<>+8(SB)/8, $0x0c0d0e0f08090a0b
GLOBL bswap32Mask<>(SB), RODATA|NOPTR, $16

// Shuffle masks that take the low three bytes of each lane, in either order,
// and pack them into the first 12 bytes. The last four bytes are zero.
DATA pack24LEMask<>+0(SB)/8, $0x0908060504020100
DATA pack24LEMask<>+8(SB)/8, $0x808080800e0d0c0a
GLOBL pack24LEMask<>(SB), RODATA|NOPTR, $16

DATA pack24BEMask<>+0(SB)/8, $0x090a040506000102
DATA pack24BEMask<>+8(SB)/8, $0x808080800c0d0e08
GLOBL pack24BEMask<>(SB), RODATA|NOPTR, $16

// The pack kernels shift each sample left by the count in the last argument
// and store its low bytes. n is a multiple of 16.

// func pack16LESSE2(dst *byte, src *int32, n int, shift uint)
TEXT ·pack16LESSE2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
pack16le_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
	PSLLL $16, X0
	PSLLL $16, X1
	PSLLL $16, X2
	PSLLL $16, X3
	PSRAL $16, X0
	PSRAL $16, X1
	PSRAL $16, X2
	PSRAL $16, X3
	PACKSSLW X1, X0
	PACKSSLW X3, X2
	MOVOU X0, 0(DI)
	MOVOU X2, 16(DI)
	ADDQ $64, SI
	ADDQ $32, DI
	SUBQ $16, CX
	JNE pack16le_loop
	RET

// func pack16BESSE2(dst *byte, src *int32, n int, shift uint)
TEXT ·pack16BESSE2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
pack16be_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
	PSLLL $16, X0
	PSLLL $16, X1
	PSLLL $16, X2
	PSLLL $16, X3
	PSRAL $16, X0
	PSRAL $16, X1
	PSRAL $16, X2
	PSRAL $16, X3
	PACKSSLW X1, X0
	PACKSSLW X3, X2
	MOVO X0, X4
	MOVO X2, X5
	PSLLW $8, X0
	PSRLW $8, X4
	PSLLW $8, X2
	PSRLW $8, X5
	POR X4, X0
	POR X5, X2
	MOVOU X0, 0(DI)
	MOVOU X2, 16(DI)
	ADDQ $64, SI
	ADDQ $32, DI
	SUBQ $16, CX
	JNE pack16be_loop
	RET

// func pack32LESSE2(dst *byte, src *int32, n int, shift uint)
TEXT ·pack32LESSE2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
pack32le_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 16(DI)
	MOVOU X2, 32(DI)
	MOVOU X3, 48(DI)
	ADDQ $64, SI
	ADDQ $64, DI
	SUBQ $16, CX
	JNE pack32le_loop
	RET

// func pack32BESSSE3(dst *byte, src *int32, n int, shift uint)
TEXT ·pack32BESSSE3(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
	MOVOU bswap32Mask<>(SB), X7
pack32be_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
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
	JNE pack32be_loop
	RET

// Each store writes 16 bytes for 12 bytes of samples. The next store
// overwrites the extra four bytes, and the caller leaves room for the last.

// func pack24LESSSE3(dst *byte, src *int32, n int, shift uint)
TEXT ·pack24LESSSE3(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
	MOVOU pack24LEMask<>(SB), X7
pack24le_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
	PSHUFB X7, X0
	PSHUFB X7, X1
	PSHUFB X7, X2
	PSHUFB X7, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 12(DI)
	MOVOU X2, 24(DI)
	MOVOU X3, 36(DI)
	ADDQ $64, SI
	ADDQ $48, DI
	SUBQ $16, CX
	JNE pack24le_loop
	RET

// func pack24BESSSE3(dst *byte, src *int32, n int, shift uint)
TEXT ·pack24BESSSE3(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
	MOVQ shift+24(FP), AX
	MOVQ AX, X8
	MOVOU pack24BEMask<>(SB), X7
pack24be_loop:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	MOVOU 32(SI), X2
	MOVOU 48(SI), X3
	PSLLL X8, X0
	PSLLL X8, X1
	PSLLL X8, X2
	PSLLL X8, X3
	PSHUFB X7, X0
	PSHUFB X7, X1
	PSHUFB X7, X2
	PSHUFB X7, X3
	MOVOU X0, 0(DI)
	MOVOU X1, 12(DI)
	MOVOU X2, 24(DI)
	MOVOU X3, 36(DI)
	ADDQ $64, SI
	ADDQ $48, DI
	SUBQ $16, CX
	JNE pack24be_loop
	RET
