//go:build !purego

#include "textflag.h"

// Four vectors per iteration. Go handles any remaining samples.
TEXT ·scale32SSE3(SB), NOSPLIT, $0-28
	MOVQ samples_base+0(FP), AX
	MOVQ samples_len+8(FP), CX
	MOVSS gain+24(FP), X4
	SHUFPS $0, X4, X4
loop32:
	MOVUPS 0(AX), X0
	MOVUPS 16(AX), X1
	MOVUPS 32(AX), X2
	MOVUPS 48(AX), X3
	MULPS X4, X0
	MULPS X4, X1
	MULPS X4, X2
	MULPS X4, X3
	MOVUPS X0, 0(AX)
	MOVUPS X1, 16(AX)
	MOVUPS X2, 32(AX)
	MOVUPS X3, 48(AX)
	ADDQ $64, AX
	SUBQ $16, CX
	JNZ loop32
	RET

TEXT ·scale64SSE3(SB), NOSPLIT, $0-32
	MOVQ samples_base+0(FP), AX
	MOVQ samples_len+8(FP), CX
	MOVDDUP gain+24(FP), X4
loop64:
	MOVUPD 0(AX), X0
	MOVUPD 16(AX), X1
	MOVUPD 32(AX), X2
	MOVUPD 48(AX), X3
	MULPD X4, X0
	MULPD X4, X1
	MULPD X4, X2
	MULPD X4, X3
	MOVUPD X0, 0(AX)
	MOVUPD X1, 16(AX)
	MOVUPD X2, 32(AX)
	MOVUPD X3, 48(AX)
	ADDQ $64, AX
	SUBQ $8, CX
	JNZ loop64
	RET

// Compare the fractional magnitude to 0.5 so values immediately below a
// half-integer round correctly. Adding signed 0.5 can introduce a false tie.
#define SCALE_PAIR \
	MULPD X7, X0; \
	MAXPD X10, X0; \
	MINPD X11, X0; \
	CVTTPD2PL X0, X2; \
	CVTPL2PD X2, X3; \
	SUBPD X3, X0; \
	MOVAPD X0, X5; \
	ANDPD X9, X5; \
	ORPD X12, X5; \
	MOVAPD X9, X4; \
	ANDNPD X0, X4; \
	MOVAPD X8, X0; \
	CMPPD X4, X0, $2; \
	ANDPD X5, X0; \
	ADDPD X3, X0; \
	CVTTPD2PL X0, X0

#define LOAD_INT_SCALE \
	MOVDDUP gain+24(FP), X7; \
	MOVDDUP lower+32(FP), X10; \
	MOVDDUP upper+40(FP), X11; \
	MOVQ $0x3fe0000000000000, DX; \
	MOVQ DX, X8; \
	MOVDDUP X8, X8; \
	MOVQ $0x8000000000000000, DX; \
	MOVQ DX, X9; \
	MOVDDUP X9, X9; \
	MOVQ $0x3ff0000000000000, DX; \
	MOVQ DX, X12; \
	MOVDDUP X12, X12

#define SCALE_INT32_PAIR(offset) \
	CVTPL2PD offset(AX), X0; \
	SCALE_PAIR; \
	MOVQ X0, offset(AX)

TEXT ·scaleInt32SSE3(SB), NOSPLIT, $0-48
	MOVQ samples_base+0(FP), AX
	MOVQ samples_len+8(FP), CX
	LOAD_INT_SCALE
loop_int32:
	SCALE_INT32_PAIR(0)
	SCALE_INT32_PAIR(8)
	SCALE_INT32_PAIR(16)
	SCALE_INT32_PAIR(24)
	ADDQ $32, AX
	SUBQ $8, CX
	JNZ loop_int32
	RET

// Scale four int16 samples already sign-extended to int32 in words.
#define SCALE_INT16_QUAD(words, offset) \
	CVTPL2PD words, X0; \
	SCALE_PAIR; \
	MOVAPD X0, X14; \
	PSRLDQ $8, words; \
	CVTPL2PD words, X0; \
	SCALE_PAIR; \
	PUNPCKLQDQ X0, X14; \
	PACKSSLW X14, X14; \
	MOVQ X14, offset(AX)

TEXT ·scaleInt16SSE3(SB), NOSPLIT, $0-48
	MOVQ samples_base+0(FP), AX
	MOVQ samples_len+8(FP), CX
	LOAD_INT_SCALE
loop_int16:
	MOVOU (AX), X6
	PXOR X1, X1
	PCMPGTW X6, X1
	MOVOU X6, X13
	PUNPCKLWL X1, X6
	PUNPCKHWL X1, X13
	SCALE_INT16_QUAD(X6, 0)
	SCALE_INT16_QUAD(X13, 8)
	ADDQ $16, AX
	SUBQ $8, CX
	JNZ loop_int16
	RET
