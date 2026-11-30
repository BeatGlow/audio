//go:build !purego

#include "textflag.h"

#define DCT_TAP(sample, weight) \
	MOVSD sample(SI), X1; \
	UNPCKLPD X1, X1; \
	MOVUPD weight(DX), X2; \
	MULPD X1, X2; \
	ADDPD X2, X0

TEXT ·mpeg1PolyphaseSIMD(SB), NOSPLIT, $0-24
	MOVQ dct+0(FP), AX
	MOVQ folded+8(FP), CX
	MOVQ packed+16(FP), DX
	MOVQ $2, R8
parity:
	MOVQ AX, DI
	MOVQ $8, R9
pair:
	MOVQ CX, SI
	PXOR X0, X0
	MOVQ $4, R10
tap:
	DCT_TAP(0, 0)
	DCT_TAP(8, 16)
	DCT_TAP(16, 32)
	DCT_TAP(24, 48)
	ADDQ $32, SI
	ADDQ $64, DX
	DECQ R10
	JNZ tap
	MOVSD X0, (DI)
	UNPCKHPD X0, X0
	MOVSD X0, 16(DI)
	ADDQ $32, DI
	DECQ R9
	JNZ pair
	ADDQ $8, AX
	ADDQ $128, CX
	DECQ R8
	JNZ parity
	RET
