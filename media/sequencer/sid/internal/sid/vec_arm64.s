//go:build !purego

#include "textflag.h"

// Lane j of an accumulator vector holds a+(j+1)*f. The vectors keep the
// full 32 bits, which is consistent modulo 2^24, and the shifts pick the
// bits that matter.

// func genSawtoothVec(dst *uint16, n int, a, f uint32)
TEXT ·genSawtoothVec(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD n+8(FP), R1
	MOVWU a+16(FP), R2
	MOVWU f+20(FP), R3
	ADDW R3, R2, R4
	ADDW R3, R4, R5
	ADDW R3, R5, R6
	ADDW R3, R6, R7
	VMOV R4, V0.S[0]
	VMOV R5, V0.S[1]
	VMOV R6, V0.S[2]
	VMOV R7, V0.S[3]
	LSLW $2, R3, R8
	VDUP R8, V2.S4
	VADD V2.S4, V0.S4, V1.S4
	LSLW $3, R3, R9
	VDUP R9, V3.S4

saw_loop:
	VSHL $8, V0.S4, V4.S4
	VSHL $8, V1.S4, V5.S4
	VUSHR $20, V4.S4, V4.S4
	VUSHR $20, V5.S4, V5.S4
	VXTN V4.S4, V6.H4
	VXTN2 V5.S4, V6.H8
	VST1.P [V6.H8], 16(R0)
	VADD V3.S4, V0.S4, V0.S4
	VADD V3.S4, V1.S4, V1.S4
	SUBS $8, R1
	BNE saw_loop
	RET

// func genPulseVec(dst *uint16, n int, a, f, pw uint32)
TEXT ·genPulseVec(SB), NOSPLIT, $0-28
	MOVD dst+0(FP), R0
	MOVD n+8(FP), R1
	MOVWU a+16(FP), R2
	MOVWU f+20(FP), R3
	MOVWU pw+24(FP), R10
	ADDW R3, R2, R4
	ADDW R3, R4, R5
	ADDW R3, R5, R6
	ADDW R3, R6, R7
	VMOV R4, V0.S[0]
	VMOV R5, V0.S[1]
	VMOV R6, V0.S[2]
	VMOV R7, V0.S[3]
	LSLW $2, R3, R8
	VDUP R8, V2.S4
	VADD V2.S4, V0.S4, V1.S4
	LSLW $3, R3, R9
	VDUP R9, V3.S4
	VDUP R10, V7.S4
	MOVW $0xfff, R11
	VDUP R11, V16.H8

pulse_loop:
	VSHL $8, V0.S4, V4.S4
	VSHL $8, V1.S4, V5.S4
	VUSHR $20, V4.S4, V4.S4
	VUSHR $20, V5.S4, V5.S4
	VCMHS V7.S4, V4.S4, V4.S4
	VCMHS V7.S4, V5.S4, V5.S4
	VXTN V4.S4, V6.H4
	VXTN2 V5.S4, V6.H8
	VAND V16.B16, V6.B16, V6.B16
	VST1.P [V6.H8], 16(R0)
	VADD V3.S4, V0.S4, V0.S4
	VADD V3.S4, V1.S4, V1.S4
	SUBS $8, R1
	BNE pulse_loop
	RET

// func genTriangleVec(dst *uint16, n int, a, f, r, rf uint32)
// The triangle is (a>>11)&0xffe, inverted when bit 23 of a^r is set. The
// inversion is a full-width XOR with the sign mask of (a^r)<<8, and the
// final AND with 0xffe cleans up the bits that do not belong.
TEXT ·genTriangleVec(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD n+8(FP), R1
	MOVWU a+16(FP), R2
	MOVWU f+20(FP), R3
	MOVWU r+24(FP), R12
	MOVWU rf+28(FP), R13
	ADDW R3, R2, R4
	ADDW R3, R4, R5
	ADDW R3, R5, R6
	ADDW R3, R6, R7
	VMOV R4, V0.S[0]
	VMOV R5, V0.S[1]
	VMOV R6, V0.S[2]
	VMOV R7, V0.S[3]
	LSLW $2, R3, R8
	VDUP R8, V2.S4
	VADD V2.S4, V0.S4, V1.S4
	LSLW $3, R3, R9
	VDUP R9, V3.S4
	MOVW $0xffe, R11
	VDUP R11, V16.H8
	ORRW R12, R13, R14
	CBNZW R14, tri_ring

tri_loop:
	VSHL $8, V0.S4, V4.S4
	VSHL $8, V1.S4, V5.S4
	VSSHR $31, V4.S4, V4.S4
	VSSHR $31, V5.S4, V5.S4
	VUSHR $11, V0.S4, V6.S4
	VUSHR $11, V1.S4, V7.S4
	VEOR V4.B16, V6.B16, V6.B16
	VEOR V5.B16, V7.B16, V7.B16
	VXTN V6.S4, V20.H4
	VXTN2 V7.S4, V20.H8
	VAND V16.B16, V20.B16, V20.B16
	VST1.P [V20.H8], 16(R0)
	VADD V3.S4, V0.S4, V0.S4
	VADD V3.S4, V1.S4, V1.S4
	SUBS $8, R1
	BNE tri_loop
	RET

tri_ring:
	ADDW R13, R12, R4
	ADDW R13, R4, R5
	ADDW R13, R5, R6
	ADDW R13, R6, R7
	VMOV R4, V8.S[0]
	VMOV R5, V8.S[1]
	VMOV R6, V8.S[2]
	VMOV R7, V8.S[3]
	LSLW $2, R13, R8
	VDUP R8, V2.S4
	VADD V2.S4, V8.S4, V9.S4
	LSLW $3, R13, R9
	VDUP R9, V10.S4

tri_ring_loop:
	VEOR V8.B16, V0.B16, V4.B16
	VEOR V9.B16, V1.B16, V5.B16
	VSHL $8, V4.S4, V4.S4
	VSHL $8, V5.S4, V5.S4
	VSSHR $31, V4.S4, V4.S4
	VSSHR $31, V5.S4, V5.S4
	VUSHR $11, V0.S4, V6.S4
	VUSHR $11, V1.S4, V7.S4
	VEOR V4.B16, V6.B16, V6.B16
	VEOR V5.B16, V7.B16, V7.B16
	VXTN V6.S4, V20.H4
	VXTN2 V7.S4, V20.H8
	VAND V16.B16, V20.B16, V20.B16
	VST1.P [V20.H8], 16(R0)
	VADD V3.S4, V0.S4, V0.S4
	VADD V3.S4, V1.S4, V1.S4
	VADD V10.S4, V8.S4, V8.S4
	VADD V10.S4, V9.S4, V9.S4
	SUBS $8, R1
	BNE tri_ring_loop
	RET

// func mixVec(out *int32, w0, w1, w2 *uint16, e0, e1, e2 *uint8, n int, vol uint32)
// sum = (w0-0x800)*e0 + (w1-0x800)*e1 + (w2-0x800)*e2 in 32 bits, then
// times the volume and an arithmetic shift right by 10.
TEXT ·mixVec(SB), NOSPLIT, $0-68
	MOVD out+0(FP), R0
	MOVD w0+8(FP), R1
	MOVD w1+16(FP), R2
	MOVD w2+24(FP), R3
	MOVD e0+32(FP), R4
	MOVD e1+40(FP), R5
	MOVD e2+48(FP), R6
	MOVD n+56(FP), R7
	MOVWU vol+64(FP), R8
	VDUP R8, V31.S4
	MOVW $0x800, R9
	VDUP R9, V30.H8

mix_loop:
	VLD1.P 16(R1), [V0.H8]
	VLD1.P 16(R2), [V1.H8]
	VLD1.P 16(R3), [V2.H8]
	VLD1.P 8(R4), [V3.B8]
	VLD1.P 8(R5), [V4.B8]
	VLD1.P 8(R6), [V5.B8]
	VSUB V30.H8, V0.H8, V0.H8
	VSUB V30.H8, V1.H8, V1.H8
	VSUB V30.H8, V2.H8, V2.H8
	VUXTL V3.B8, V3.H8
	VUXTL V4.B8, V4.H8
	VUXTL V5.B8, V5.H8
	VSMULL V3.H4, V0.H4, V16.S4
	VSMULL2 V3.H8, V0.H8, V17.S4
	VSMLAL V4.H4, V1.H4, V16.S4
	VSMLAL2 V4.H8, V1.H8, V17.S4
	VSMLAL V5.H4, V2.H4, V16.S4
	VSMLAL2 V5.H8, V2.H8, V17.S4
	VMUL V31.S4, V16.S4, V16.S4
	VMUL V31.S4, V17.S4, V17.S4
	VSSHR $10, V16.S4, V16.S4
	VSSHR $10, V17.S4, V17.S4
	VST1.P [V16.S4, V17.S4], 32(R0)
	SUBS $8, R7
	BNE mix_loop
	RET

// func fill8Vec(dst *uint8, n int, x uint8)
TEXT ·fill8Vec(SB), NOSPLIT, $0-17
	MOVD dst+0(FP), R0
	MOVD n+8(FP), R1
	MOVBU x+16(FP), R2
	VDUP R2, V0.B16
	VMOV V0.B16, V1.B16

fill8_loop:
	VST1.P [V0.B16, V1.B16], 32(R0)
	SUBS $32, R1
	BNE fill8_loop
	RET

// func fill16Vec(dst *uint16, n int, x uint16)
TEXT ·fill16Vec(SB), NOSPLIT, $0-18
	MOVD dst+0(FP), R0
	MOVD n+8(FP), R1
	MOVHU x+16(FP), R2
	VDUP R2, V0.H8
	VMOV V0.B16, V1.B16

fill16_loop:
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $16, R1
	BNE fill16_loop
	RET
