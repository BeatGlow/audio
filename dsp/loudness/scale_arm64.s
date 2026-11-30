//go:build !purego

#include "textflag.h"

// Four vectors per iteration. Go handles any remaining samples.
TEXT ·scale32NEON(SB), NOSPLIT, $0-28
	MOVD samples_base+0(FP), R0
	MOVD samples_len+8(FP), R1
	FMOVS gain+24(FP), F4
	VDUP V4.S[0], V4.S4
loop32:
	VLD1 (R0), [V0.B16, V1.B16, V2.B16, V3.B16]
	VFMUL V4.S4, V0.S4, V0.S4
	VFMUL V4.S4, V1.S4, V1.S4
	VFMUL V4.S4, V2.S4, V2.S4
	VFMUL V4.S4, V3.S4, V3.S4
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUBS $16, R1
	BNE loop32
	RET

TEXT ·scale64NEON(SB), NOSPLIT, $0-32
	MOVD samples_base+0(FP), R0
	MOVD samples_len+8(FP), R1
	MOVD gain+24(FP), R2
	VDUP R2, V4.D2
loop64:
	VLD1 (R0), [V0.B16, V1.B16, V2.B16, V3.B16]
	VFMUL V4.D2, V0.D2, V0.D2
	VFMUL V4.D2, V1.D2, V1.D2
	VFMUL V4.D2, V2.D2, V2.D2
	VFMUL V4.D2, V3.D2, V3.D2
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUBS $8, R1
	BNE loop64
	RET

TEXT ·scaleInt32NEON(SB), NOSPLIT, $0-48
	MOVD samples_base+0(FP), R0
	MOVD samples_len+8(FP), R1
	MOVD gain+24(FP), R2
	VDUP R2, V4.D2
	MOVD lower+32(FP), R2
	VDUP R2, V5.D2
	MOVD upper+40(FP), R2
	VDUP R2, V6.D2
loop_int32:
	VLD1 (R0), [V2.S4]
	VSSHLL $0, V2.S2, V0.D2
	VSSHLL2 $0, V2.S4, V1.D2
	VSCVTF V0.D2, V0.D2
	VSCVTF V1.D2, V1.D2
	VFMUL V4.D2, V0.D2, V0.D2
	VFMUL V4.D2, V1.D2, V1.D2
	VFMAX V5.D2, V0.D2, V0.D2
	VFMAX V5.D2, V1.D2, V1.D2
	VFMIN V6.D2, V0.D2, V0.D2
	VFMIN V6.D2, V1.D2, V1.D2
	// FCVTAS rounds float64 lanes to int64, with ties away from zero.
	WORD $0x4e61c800 // FCVTAS V0.2D, V0.2D
	WORD $0x4e61c821 // FCVTAS V1.2D, V1.2D
	VSQXTN V0.D2, V2.S2
	VSQXTN2 V1.D2, V2.S4
	VST1.P [V2.S4], 16(R0)
	SUBS $4, R1
	BNE loop_int32
	RET
