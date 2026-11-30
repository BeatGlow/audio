//go:build !purego

#include "textflag.h"

#define ANALYSIS_TAP \
	VLD1R.P 8(R4), [V4.D2]; \
	VLD1.P 64(R2), [V5.D2, V6.D2, V7.D2, V8.D2]; \
	VFMLA V4.D2, V5.D2, V0.D2; \
	VFMLA V4.D2, V6.D2, V1.D2; \
	VFMLA V4.D2, V7.D2, V2.D2; \
	VFMLA V4.D2, V8.D2, V3.D2

// ARM64 Go fuses the scalar tap multiplication and addition.
TEXT ·mpeg1AnalysisSIMD(SB), NOSPLIT, $0-24
	MOVD bands+0(FP), R0
	MOVD folded+8(FP), R1
	MOVD weights+16(FP), R2
	MOVD $4, R3
group:
	MOVD R1, R4
	MOVD $16, R5
	VEOR V0.B16, V0.B16, V0.B16
	VEOR V1.B16, V1.B16, V1.B16
	VEOR V2.B16, V2.B16, V2.B16
	VEOR V3.B16, V3.B16, V3.B16
tap:
	ANALYSIS_TAP
	ANALYSIS_TAP
	ANALYSIS_TAP
	ANALYSIS_TAP
	SUBS $1, R5
	BNE tap
	VST1.P [V0.D2, V1.D2, V2.D2, V3.D2], 64(R0)
	SUBS $1, R3
	BNE group
	RET
