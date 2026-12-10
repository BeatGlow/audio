//go:build !purego

#include "textflag.h"

// The pack kernels shift each sample left by the count in the last argument
// and store its low bytes. n is a multiple of 16.

// func pack16LENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack16LENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V16.S4
pack16le_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V16.S4, V0.S4, V0.S4
	VUSHL V16.S4, V1.S4, V1.S4
	VUSHL V16.S4, V2.S4, V2.S4
	VUSHL V16.S4, V3.S4, V3.S4
	VXTN V0.S4, V4.H4
	VXTN2 V1.S4, V4.H8
	VXTN V2.S4, V5.H4
	VXTN2 V3.S4, V5.H8
	VST1.P [V4.H8, V5.H8], 32(R0)
	SUBS $16, R2
	BNE pack16le_loop
	RET

// func pack16BENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack16BENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V16.S4
pack16be_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V16.S4, V0.S4, V0.S4
	VUSHL V16.S4, V1.S4, V1.S4
	VUSHL V16.S4, V2.S4, V2.S4
	VUSHL V16.S4, V3.S4, V3.S4
	VXTN V0.S4, V4.H4
	VXTN2 V1.S4, V4.H8
	VXTN V2.S4, V5.H4
	VXTN2 V3.S4, V5.H8
	VREV16 V4.B16, V4.B16
	VREV16 V5.B16, V5.B16
	VST1.P [V4.B16, V5.B16], 32(R0)
	SUBS $16, R2
	BNE pack16be_loop
	RET

// func pack32LENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack32LENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V16.S4
pack32le_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V16.S4, V0.S4, V0.S4
	VUSHL V16.S4, V1.S4, V1.S4
	VUSHL V16.S4, V2.S4, V2.S4
	VUSHL V16.S4, V3.S4, V3.S4
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R0)
	SUBS $16, R2
	BNE pack32le_loop
	RET

// func pack32BENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack32BENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V16.S4
pack32be_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V16.S4, V0.S4, V0.S4
	VUSHL V16.S4, V1.S4, V1.S4
	VUSHL V16.S4, V2.S4, V2.S4
	VUSHL V16.S4, V3.S4, V3.S4
	VREV32 V0.B16, V0.B16
	VREV32 V1.B16, V1.B16
	VREV32 V2.B16, V2.B16
	VREV32 V3.B16, V3.B16
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R0)
	SUBS $16, R2
	BNE pack32be_loop
	RET

// Each iteration narrows 16 shifted samples into three byte planes, the low,
// middle and high byte, and stores them interleaved with ST3.

// func pack24LENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack24LENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V20.S4
pack24le_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V20.S4, V0.S4, V0.S4
	VUSHL V20.S4, V1.S4, V1.S4
	VUSHL V20.S4, V2.S4, V2.S4
	VUSHL V20.S4, V3.S4, V3.S4
	VXTN V0.S4, V4.H4
	VXTN2 V1.S4, V4.H8
	VXTN V2.S4, V5.H4
	VXTN2 V3.S4, V5.H8
	VSHRN $16, V0.S4, V6.H4
	VSHRN2 $16, V1.S4, V6.H8
	VSHRN $16, V2.S4, V7.H4
	VSHRN2 $16, V3.S4, V7.H8
	VXTN V4.H8, V16.B8
	VXTN2 V5.H8, V16.B16
	VSHRN $8, V4.H8, V17.B8
	VSHRN2 $8, V5.H8, V17.B16
	VXTN V6.H8, V18.B8
	VXTN2 V7.H8, V18.B16
	VST3.P [V16.B16, V17.B16, V18.B16], 48(R0)
	SUBS $16, R2
	BNE pack24le_loop
	RET

// func pack24BENEON(dst *byte, src *int32, n int, shift uint)
TEXT ·pack24BENEON(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD n+16(FP), R2
	MOVD shift+24(FP), R3
	VDUP R3, V20.S4
pack24be_loop:
	VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]
	VUSHL V20.S4, V0.S4, V0.S4
	VUSHL V20.S4, V1.S4, V1.S4
	VUSHL V20.S4, V2.S4, V2.S4
	VUSHL V20.S4, V3.S4, V3.S4
	VXTN V0.S4, V4.H4
	VXTN2 V1.S4, V4.H8
	VXTN V2.S4, V5.H4
	VXTN2 V3.S4, V5.H8
	VSHRN $16, V0.S4, V6.H4
	VSHRN2 $16, V1.S4, V6.H8
	VSHRN $16, V2.S4, V7.H4
	VSHRN2 $16, V3.S4, V7.H8
	VXTN V4.H8, V18.B8
	VXTN2 V5.H8, V18.B16
	VSHRN $8, V4.H8, V17.B8
	VSHRN2 $8, V5.H8, V17.B16
	VXTN V6.H8, V16.B8
	VXTN2 V7.H8, V16.B16
	VST3.P [V16.B16, V17.B16, V18.B16], 48(R0)
	SUBS $16, R2
	BNE pack24be_loop
	RET
