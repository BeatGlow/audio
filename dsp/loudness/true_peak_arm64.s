//go:build !purego

#include "textflag.h"

// Each pair of coefficient vectors holds the four phases for a single tap.
#define PEAK_TAP(lo, hi) \
	VLD1R.P 8(R3), [V4.D2]; \
	VFMUL V4.D2, lo.D2, V2.D2; \
	VFMUL V4.D2, hi.D2, V3.D2; \
	VFADD V2.D2, V0.D2, V0.D2; \
	VFADD V3.D2, V1.D2, V1.D2

TEXT ·interpolatedPeakNEON(SB), NOSPLIT, $0-40
	MOVD samples_base+0(FP), R0
	MOVD samples_len+8(FP), R1
	MOVD coefficients+24(FP), R2
	SUB $11, R1 // The input starts with 11 history samples.
	VLD1.P 64(R2), [V8.D2, V9.D2, V10.D2, V11.D2]
	VLD1.P 64(R2), [V12.D2, V13.D2, V14.D2, V15.D2]
	VLD1.P 64(R2), [V16.D2, V17.D2, V18.D2, V19.D2]
	VLD1.P 64(R2), [V20.D2, V21.D2, V22.D2, V23.D2]
	VLD1.P 64(R2), [V24.D2, V25.D2, V26.D2, V27.D2]
	VLD1 (R2), [V28.D2, V29.D2, V30.D2, V31.D2]
	VEOR V5.B16, V5.B16, V5.B16
	VEOR V6.B16, V6.B16, V6.B16
peak_loop:
	MOVD R0, R3
	VEOR V0.B16, V0.B16, V0.B16
	VEOR V1.B16, V1.B16, V1.B16
	PEAK_TAP(V8, V9)
	PEAK_TAP(V10, V11)
	PEAK_TAP(V12, V13)
	PEAK_TAP(V14, V15)
	PEAK_TAP(V16, V17)
	PEAK_TAP(V18, V19)
	PEAK_TAP(V20, V21)
	PEAK_TAP(V22, V23)
	PEAK_TAP(V24, V25)
	PEAK_TAP(V26, V27)
	PEAK_TAP(V28, V29)
	PEAK_TAP(V30, V31)
	// The final tap also loaded the unfiltered input sample.
	VFABS V4.D2, V4.D2
	VFABS V0.D2, V0.D2
	VFABS V1.D2, V1.D2
	VFMAX V4.D2, V5.D2, V5.D2
	VFMAX V0.D2, V5.D2, V5.D2
	VFMAX V1.D2, V6.D2, V6.D2
	ADD $8, R0
	SUBS $1, R1
	BNE peak_loop
	VFMAX V6.D2, V5.D2, V5.D2
	VFMAXP V5.D2, V5.D2, V5.D2
	FMOVD F5, ret+32(FP)
	RET
