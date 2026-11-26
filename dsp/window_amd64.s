//go:build !purego

#include "textflag.h"

// The precomputed coefficients differ between windows. SSE2 is available
// on every AMD64 target. Each iteration gathers and weights four frames.
#define WINDOW_KERNEL(NAME) \
TEXT NAME(SB), NOSPLIT, $0-120; \
	MOVQ real_base+0(FP), AX; \
	MOVQ imag_base+24(FP), BX; \
	MOVQ src_base+48(FP), CX; \
	MOVQ weights_base+72(FP), DX; \
	MOVQ order_base+96(FP), SI; \
	MOVQ real_len+8(FP), DI; \
window_loop: \
	MOVQ 0(SI), R8; \
	MOVQ 8(SI), R9; \
	MOVLPS (CX)(R8*8), X0; \
	MOVHPS (CX)(R9*8), X0; \
	MOVQ 16(SI), R8; \
	MOVQ 24(SI), R9; \
	MOVLPS (CX)(R8*8), X1; \
	MOVHPS (CX)(R9*8), X1; \
	MOVAPS X0, X2; \
	SHUFPS $0x88, X1, X0; \
	SHUFPS $0xdd, X1, X2; \
	MOVUPS (DX), X3; \
	MULPS X3, X0; \
	MULPS X3, X2; \
	MOVUPS X0, (AX); \
	MOVUPS X2, (BX); \
	ADDQ $16, AX; \
	ADDQ $16, BX; \
	ADDQ $16, DX; \
	ADDQ $32, SI; \
	SUBQ $4, DI; \
	JNZ window_loop; \
	RET

WINDOW_KERNEL(·hann)
WINDOW_KERNEL(·hamming)
