//go:build !purego

#include "textflag.h"

TEXT ·spectrumMagnitudes(SB), NOSPLIT, $0-100
	MOVD dstL_base+0(FP), R0
	MOVD dstR_base+24(FP), R1
	MOVD real_base+48(FP), R2
	MOVD imag_base+72(FP), R3
	MOVD real_len+56(FP), R4
	FMOVS gain+96(FP), F6
	VDUP V6.S[0], V6.S4
	LSR $1, R4, R5
	SUB $1, R5

	// Forward pointers start at bin one, mirrored pointers at bin N-1.
	ADD R4<<2, R2, R6
	ADD R4<<2, R3, R7
	SUB $4, R6
	SUB $4, R7
	ADD $4, R0
	ADD $4, R1
	ADD $4, R2
	ADD $4, R3
	CMP $4, R5
	BLT magnitude_tail

magnitude_loop:
	VLD1.P 16(R2), [V0.S4]
	VLD1.P 16(R3), [V1.S4]
	SUB $12, R6, R8
	SUB $12, R7, R9
	VLD1 (R8), [V2.S4]
	VLD1 (R9), [V3.S4]
	VREV64 V2.S4, V2.S4
	VREV64 V3.S4, V3.S4
	VEXT $8, V2.B16, V2.B16, V2.B16
	VEXT $8, V3.B16, V3.B16, V3.B16

	VFADD V2.S4, V0.S4, V4.S4
	VFSUB V3.S4, V1.S4, V5.S4
	VFADD V3.S4, V1.S4, V1.S4
	VFSUB V0.S4, V2.S4, V2.S4
	VFMUL V4.S4, V4.S4, V4.S4
	VFMUL V5.S4, V5.S4, V5.S4
	VFMUL V1.S4, V1.S4, V1.S4
	VFMUL V2.S4, V2.S4, V2.S4
	VFADD V5.S4, V4.S4, V4.S4
	VFADD V2.S4, V1.S4, V1.S4
	VFSQRT V4.S4, V4.S4
	VFSQRT V1.S4, V1.S4
	VFMUL V6.S4, V4.S4, V4.S4
	VFMUL V6.S4, V1.S4, V1.S4
	VST1.P [V4.S4], 16(R0)
	VST1.P [V1.S4], 16(R1)
	SUB $16, R6
	SUB $16, R7
	SUB $4, R5
	CMP $4, R5
	BGE magnitude_loop

magnitude_tail:
	CBZ R5, magnitude_done
magnitude_tail_loop:
	FMOVS.P 4(R2), F0
	FMOVS.P 4(R3), F1
	FMOVS.P -4(R6), F2
	FMOVS.P -4(R7), F3
	FADDS F2, F0, F4
	FSUBS F3, F1, F5
	FADDS F3, F1, F1
	FSUBS F0, F2, F2
	FMULS F4, F4, F4
	FMULS F5, F5, F5
	FMULS F1, F1, F1
	FMULS F2, F2, F2
	FADDS F5, F4, F4
	FADDS F2, F1, F1
	FSQRTS F4, F4
	FSQRTS F1, F1
	FMULS F6, F4, F4
	FMULS F6, F1, F1
	FMOVS.P F4, 4(R0)
	FMOVS.P F1, 4(R1)
	SUBS $1, R5
	BNE magnitude_tail_loop

magnitude_done:
	RET
