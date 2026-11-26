//go:build !purego

#include "textflag.h"

// SSE2 is part of the AMD64 baseline.
TEXT ·spectrumMagnitudes(SB), NOSPLIT, $0-100
	MOVQ dstL_base+0(FP), AX
	MOVQ dstR_base+24(FP), BX
	MOVQ real_base+48(FP), CX
	MOVQ imag_base+72(FP), DX
	MOVQ real_len+56(FP), SI
	MOVSS gain+96(FP), X6
	SHUFPS $0, X6, X6

	// Forward pointers start at bin one, mirrored pointers at bin N-1.
	LEAQ -4(CX)(SI*4), R8
	LEAQ -4(DX)(SI*4), R9
	SHRQ $1, SI
	DECQ SI
	ADDQ $4, AX
	ADDQ $4, BX
	ADDQ $4, CX
	ADDQ $4, DX
	CMPQ SI, $4
	JB magnitude_tail

magnitude_loop:
	MOVUPS (CX), X0
	MOVUPS (DX), X1
	MOVUPS -12(R8), X2
	MOVUPS -12(R9), X3
	SHUFPS $0x1b, X2, X2
	SHUFPS $0x1b, X3, X3

	MOVAPS X0, X4
	MOVAPS X1, X5
	ADDPS X2, X4
	SUBPS X3, X5
	ADDPS X3, X1
	SUBPS X0, X2
	MULPS X4, X4
	MULPS X5, X5
	MULPS X1, X1
	MULPS X2, X2
	ADDPS X5, X4
	ADDPS X2, X1
	SQRTPS X4, X4
	SQRTPS X1, X1
	MULPS X6, X4
	MULPS X6, X1
	MOVUPS X4, (AX)
	MOVUPS X1, (BX)
	ADDQ $16, AX
	ADDQ $16, BX
	ADDQ $16, CX
	ADDQ $16, DX
	SUBQ $16, R8
	SUBQ $16, R9
	SUBQ $4, SI
	CMPQ SI, $4
	JAE magnitude_loop

magnitude_tail:
	TESTQ SI, SI
	JZ magnitude_done
magnitude_tail_loop:
	MOVSS (CX), X0
	MOVSS (DX), X1
	MOVSS (R8), X2
	MOVSS (R9), X3
	MOVAPS X0, X4
	MOVAPS X1, X5
	ADDSS X2, X4
	SUBSS X3, X5
	ADDSS X3, X1
	SUBSS X0, X2
	MULSS X4, X4
	MULSS X5, X5
	MULSS X1, X1
	MULSS X2, X2
	ADDSS X5, X4
	ADDSS X2, X1
	SQRTSS X4, X4
	SQRTSS X1, X1
	MULSS X6, X4
	MULSS X6, X1
	MOVSS X4, (AX)
	MOVSS X1, (BX)
	ADDQ $4, AX
	ADDQ $4, BX
	ADDQ $4, CX
	ADDQ $4, DX
	SUBQ $4, R8
	SUBQ $4, R9
	DECQ SI
	JNZ magnitude_tail_loop

magnitude_done:
	RET
