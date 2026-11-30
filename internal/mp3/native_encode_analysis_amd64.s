//go:build !purego

#include "textflag.h"

#define ANALYSIS_ADD(weight, accum) \
	MOVUPD weight(DX), X5; \
	MULPD X4, X5; \
	ADDPD X5, accum

#define ANALYSIS_TAP(sample, w0, w1, w2, w3) \
	MOVSD sample(SI), X4; \
	UNPCKLPD X4, X4; \
	ANALYSIS_ADD(w0, X0); \
	ANALYSIS_ADD(w1, X1); \
	ANALYSIS_ADD(w2, X2); \
	ANALYSIS_ADD(w3, X3)

// The scalar Go loop uses separate multiplication and addition on AMD64.
TEXT ·mpeg1AnalysisSIMD(SB), NOSPLIT, $0-24
	MOVQ bands+0(FP), AX
	MOVQ folded+8(FP), CX
	MOVQ weights+16(FP), DX
	MOVQ $4, R8
group:
	MOVQ CX, SI
	MOVQ $16, R9
	PXOR X0, X0
	PXOR X1, X1
	PXOR X2, X2
	PXOR X3, X3
tap:
	ANALYSIS_TAP(0, 0, 16, 32, 48)
	ANALYSIS_TAP(8, 64, 80, 96, 112)
	ANALYSIS_TAP(16, 128, 144, 160, 176)
	ANALYSIS_TAP(24, 192, 208, 224, 240)
	ADDQ $32, SI
	ADDQ $256, DX
	DECQ R9
	JNZ tap
	MOVUPD X0, 0(AX)
	MOVUPD X1, 16(AX)
	MOVUPD X2, 32(AX)
	MOVUPD X3, 48(AX)
	ADDQ $64, AX
	DECQ R8
	JNZ group
	RET
