//go:build !purego

#include "textflag.h"

// func unpack24LENEON(dst *int32, src *byte, n int)
//
// n is a multiple of 16. Each iteration splits 16 samples into byte planes
// with LD3, zips the low and middle bytes into 16-bit values, sign-extends
// the high byte and zips the two halves into 32-bit samples.
TEXT ·unpack24LENEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
unpack24le_loop:
	VLD3.P 48(R1), [V0.B16, V1.B16, V2.B16]
	VZIP1 V1.B16, V0.B16, V3.B16
	VZIP2 V1.B16, V0.B16, V4.B16
	VSXTL V2.B8, V5.H8
	VSXTL2 V2.B16, V6.H8
	VZIP1 V5.H8, V3.H8, V16.H8
	VZIP2 V5.H8, V3.H8, V17.H8
	VZIP1 V6.H8, V4.H8, V18.H8
	VZIP2 V6.H8, V4.H8, V19.H8
	VST1.P [V16.S4, V17.S4, V18.S4, V19.S4], 64(R0)
	SUBS $16, R2
	BNE unpack24le_loop
	RET

// func unpack24BENEON(dst *int32, src *byte, n int)
TEXT ·unpack24BENEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
unpack24be_loop:
	VLD3.P 48(R1), [V0.B16, V1.B16, V2.B16]
	VZIP1 V1.B16, V2.B16, V3.B16
	VZIP2 V1.B16, V2.B16, V4.B16
	VSXTL V0.B8, V5.H8
	VSXTL2 V0.B16, V6.H8
	VZIP1 V5.H8, V3.H8, V16.H8
	VZIP2 V5.H8, V3.H8, V17.H8
	VZIP1 V6.H8, V4.H8, V18.H8
	VZIP2 V6.H8, V4.H8, V19.H8
	VST1.P [V16.S4, V17.S4, V18.S4, V19.S4], 64(R0)
	SUBS $16, R2
	BNE unpack24be_loop
	RET
