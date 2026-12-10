//go:build !purego

#include "textflag.h"

// func unpack16LENEON(dst *int32, src *byte, n int)
//
// n is a multiple of 16. Each iteration sign-extends 16 samples.
TEXT ·unpack16LENEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
unpack16le_loop:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VSXTL V0.H4, V2.S4
	VSXTL2 V0.H8, V3.S4
	VSXTL V1.H4, V4.S4
	VSXTL2 V1.H8, V5.S4
	VST1.P [V2.S4, V3.S4, V4.S4, V5.S4], 64(R0)
	SUBS $16, R2
	BNE unpack16le_loop
	RET

// func unpack16BENEON(dst *int32, src *byte, n int)
TEXT ·unpack16BENEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
unpack16be_loop:
	VLD1.P 32(R1), [V0.B16, V1.B16]
	VREV16 V0.B16, V0.B16
	VREV16 V1.B16, V1.B16
	VSXTL V0.H4, V2.S4
	VSXTL2 V0.H8, V3.S4
	VSXTL V1.H4, V4.S4
	VSXTL2 V1.H8, V5.S4
	VST1.P [V2.S4, V3.S4, V4.S4, V5.S4], 64(R0)
	SUBS $16, R2
	BNE unpack16be_loop
	RET

// func unpack32BENEON(dst *int32, src *byte, n int)
TEXT ·unpack32BENEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
unpack32be_loop:
	VLD1.P 64(R1), [V0.B16, V1.B16, V2.B16, V3.B16]
	VREV32 V0.B16, V0.B16
	VREV32 V1.B16, V1.B16
	VREV32 V2.B16, V2.B16
	VREV32 V3.B16, V3.B16
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUBS $16, R2
	BNE unpack32be_loop
	RET
