//go:build !purego

#include "textflag.h"

DATA mixSignMask<>+0(SB)/8, $0x8000000000000000
GLOBL mixSignMask<>(SB), RODATA|NOPTR, $8
DATA mixBelowHalf<>+0(SB)/8, $0x3fdfffffffffffff
GLOBL mixBelowHalf<>(SB), RODATA|NOPTR, $8

// Eight samples per iteration in two vectors of four doubles. The term loop
// runs inside, so every product is rounded to double and added in order.
TEXT ·mixF32Vector(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ n+8(FP), CX
	MOVQ data+16(FP), SI
	MOVQ stride+24(FP), R8
	SHLQ $2, R8
	MOVQ terms+32(FP), R9
	MOVQ count+40(FP), R10
	XORQ AX, AX

loop_f32:
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1
	MOVQ   R9, R11
	MOVQ   R10, R12

term_f32:
	MOVQ         0(R11), BX
	IMULQ        R8, BX
	ADDQ         SI, BX
	VCVTPS2PD    0(BX)(AX*1), Y2
	VCVTPS2PD    16(BX)(AX*1), Y3
	VBROADCASTSD 8(R11), Y4
	VMULPD       Y4, Y2, Y2
	VMULPD       Y4, Y3, Y3
	VADDPD       Y2, Y0, Y0
	VADDPD       Y3, Y1, Y1
	ADDQ         $16, R11
	DECQ         R12
	JNZ          term_f32

	VCVTPD2PSY Y0, X0
	VCVTPD2PSY Y1, X1
	VMOVUPS    X0, 0(DI)(AX*1)
	VMOVUPS    X1, 16(DI)(AX*1)
	ADDQ       $32, AX
	SUBQ       $8, CX
	JNZ        loop_f32
	VZEROUPPER
	RET

// The int32 kernel clamps, then rounds half away from zero by truncating the
// magnitude plus the largest double below one half and restoring the sign.
TEXT ·mixI32Vector(SB), NOSPLIT, $0-64
	MOVQ         dst+0(FP), DI
	MOVQ         n+8(FP), CX
	MOVQ         data+16(FP), SI
	MOVQ         stride+24(FP), R8
	SHLQ         $2, R8
	MOVQ         terms+32(FP), R9
	MOVQ         count+40(FP), R10
	VBROADCASTSD lower+48(FP), Y14
	VBROADCASTSD upper+56(FP), Y15
	VBROADCASTSD mixSignMask<>(SB), Y13
	VBROADCASTSD mixBelowHalf<>(SB), Y12
	XORQ         AX, AX

loop_i32:
	VXORPD Y0, Y0, Y0
	VXORPD Y1, Y1, Y1
	MOVQ   R9, R11
	MOVQ   R10, R12

term_i32:
	MOVQ         0(R11), BX
	IMULQ        R8, BX
	ADDQ         SI, BX
	VCVTDQ2PD    0(BX)(AX*1), Y2
	VCVTDQ2PD    16(BX)(AX*1), Y3
	VBROADCASTSD 8(R11), Y4
	VMULPD       Y4, Y2, Y2
	VMULPD       Y4, Y3, Y3
	VADDPD       Y2, Y0, Y0
	VADDPD       Y3, Y1, Y1
	ADDQ         $16, R11
	DECQ         R12
	JNZ          term_i32

	VMAXPD      Y14, Y0, Y0
	VMAXPD      Y14, Y1, Y1
	VMINPD      Y15, Y0, Y0
	VMINPD      Y15, Y1, Y1
	VANDPD      Y13, Y0, Y5
	VANDPD      Y13, Y1, Y6
	VXORPD      Y5, Y0, Y0
	VXORPD      Y6, Y1, Y1
	VADDPD      Y12, Y0, Y0
	VADDPD      Y12, Y1, Y1
	VROUNDPD    $3, Y0, Y0
	VROUNDPD    $3, Y1, Y1
	VORPD       Y5, Y0, Y0
	VORPD       Y6, Y1, Y1
	VCVTTPD2DQY Y0, X0
	VCVTTPD2DQY Y1, X1
	VMOVDQU     X0, 0(DI)(AX*1)
	VMOVDQU     X1, 16(DI)(AX*1)
	ADDQ        $32, AX
	SUBQ        $8, CX
	JNZ         loop_i32
	VZEROUPPER
	RET
