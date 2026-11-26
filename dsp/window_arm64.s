//go:build !purego

#include "textflag.h"

// The precomputed coefficients differ between windows. Both kernels gather
// four stereo frames, split the channels, and apply the four weights.
#define WINDOW_KERNEL(NAME) \
TEXT NAME(SB), NOSPLIT, $0-120; \
	MOVD real_base+0(FP), R0; \
	MOVD imag_base+24(FP), R1; \
	MOVD src_base+48(FP), R2; \
	MOVD weights_base+72(FP), R3; \
	MOVD order_base+96(FP), R4; \
	MOVD real_len+8(FP), R5; \
window_loop: \
	LDP.P 16(R4), (R6, R7); \
	FMOVD (R2)(R6<<3), F0; \
	MOVD (R2)(R7<<3), R7; \
	VMOV R7, V0.D[1]; \
	LDP.P 16(R4), (R6, R7); \
	FMOVD (R2)(R6<<3), F1; \
	MOVD (R2)(R7<<3), R7; \
	VMOV R7, V1.D[1]; \
	VUZP1 V1.S4, V0.S4, V2.S4; \
	VUZP2 V1.S4, V0.S4, V3.S4; \
	VLD1.P 16(R3), [V4.S4]; \
	VFMUL V4.S4, V2.S4, V2.S4; \
	VFMUL V4.S4, V3.S4, V3.S4; \
	VST1.P [V2.S4], 16(R0); \
	VST1.P [V3.S4], 16(R1); \
	SUBS $4, R5; \
	BNE window_loop; \
	RET

WINDOW_KERNEL(·hann)
WINDOW_KERNEL(·hamming)
