//go:build !purego

#include "textflag.h"

#define DCT_TAP \
	VLD1R.P 8(R5), [V1.D2]; \
	VLD1.P 16(R2), [V2.D2]; \
	VFMUL V1.D2, V2.D2, V2.D2; \
	VFADD V2.D2, V0.D2, V0.D2

TEXT ·mpeg1PolyphaseSIMD(SB), NOSPLIT, $0-24
	MOVD dct+0(FP), R0
	MOVD folded+8(FP), R1
	MOVD packed+16(FP), R2
	MOVD $2, R3
parity:
	MOVD R0, R4
	MOVD $8, R6
pair:
	MOVD R1, R5
	VEOR V0.B16, V0.B16, V0.B16
	MOVD $4, R7
tap:
	DCT_TAP
	DCT_TAP
	DCT_TAP
	DCT_TAP
	SUBS $1, R7
	BNE tap
	VMOV V0.D[0], R8
	VMOV V0.D[1], R9
	MOVD R8, (R4)
	MOVD R9, 16(R4)
	ADD $32, R4
	SUBS $1, R6
	BNE pair
	ADD $8, R0
	ADD $128, R1
	SUBS $1, R3
	BNE parity
	RET
