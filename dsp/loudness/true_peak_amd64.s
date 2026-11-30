//go:build !purego

#include "textflag.h"

// Each pair of coefficient vectors holds the four phases for a single tap.
#define PEAK_TAP(sample, lo, hi) \
	MOVDDUP sample(AX), X4; \
	MOVUPD lo(DX), X2; \
	MOVUPD hi(DX), X3; \
	MULPD X4, X2; \
	MULPD X4, X3; \
	ADDPD X2, X0; \
	ADDPD X3, X1

TEXT ·interpolatedPeakSSE3(SB), NOSPLIT, $0-40
	MOVQ samples_base+0(FP), AX
	MOVQ samples_len+8(FP), CX
	MOVQ coefficients+24(FP), DX
	SUBQ $11, CX // The input starts with 11 history samples.
	PXOR X5, X5
	PXOR X6, X6
	PCMPEQL X7, X7
	PSRLQ $1, X7 // Absolute value mask.
peak_loop:
	PXOR X0, X0
	PXOR X1, X1
	PEAK_TAP(0, 0, 16)
	PEAK_TAP(8, 32, 48)
	PEAK_TAP(16, 64, 80)
	PEAK_TAP(24, 96, 112)
	PEAK_TAP(32, 128, 144)
	PEAK_TAP(40, 160, 176)
	PEAK_TAP(48, 192, 208)
	PEAK_TAP(56, 224, 240)
	PEAK_TAP(64, 256, 272)
	PEAK_TAP(72, 288, 304)
	PEAK_TAP(80, 320, 336)
	PEAK_TAP(88, 352, 368)
	// The final tap also loaded the unfiltered input sample.
	ANDPD X7, X4
	ANDPD X7, X0
	ANDPD X7, X1
	MAXPD X4, X5
	MAXPD X0, X5
	MAXPD X1, X6
	ADDQ $8, AX
	DECQ CX
	JNZ peak_loop
	MAXPD X6, X5
	MOVAPD X5, X6
	SHUFPD $1, X6, X6
	MAXSD X6, X5
	MOVSD X5, ret+32(FP)
	RET
