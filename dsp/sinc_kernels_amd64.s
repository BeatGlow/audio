//go:build !purego

#include "textflag.h"

// func dot2FMA(x, a, d *float32, n int, out *[2]float32)
// Dot products of x with a and with d; n is a positive multiple of four.
TEXT ·dot2FMA(SB), NOSPLIT, $0-40
	MOVQ x+0(FP), AX
	MOVQ a+8(FP), BX
	MOVQ d+16(FP), CX
	MOVQ n+24(FP), DX
	MOVQ out+32(FP), SI
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3
	CMPQ DX, $16
	JB dot_eight_check

dot_sixteen:
	VMOVUPS (AX), Y4
	VMOVUPS 32(AX), Y5
	VFMADD231PS (BX), Y4, Y0
	VFMADD231PS (CX), Y4, Y2
	VFMADD231PS 32(BX), Y5, Y1
	VFMADD231PS 32(CX), Y5, Y3
	ADDQ $64, AX
	ADDQ $64, BX
	ADDQ $64, CX
	SUBQ $16, DX
	CMPQ DX, $16
	JAE dot_sixteen

dot_eight_check:
	CMPQ DX, $8
	JB dot_reduce
	VMOVUPS (AX), Y4
	VFMADD231PS (BX), Y4, Y0
	VFMADD231PS (CX), Y4, Y2
	ADDQ $32, AX
	ADDQ $32, BX
	ADDQ $32, CX
	SUBQ $8, DX

dot_reduce:
	VADDPS Y1, Y0, Y0
	VADDPS Y3, Y2, Y2
	VEXTRACTF128 $1, Y0, X1
	VADDPS X1, X0, X0
	VEXTRACTF128 $1, Y2, X3
	VADDPS X3, X2, X2
	TESTQ DX, DX
	JZ dot_sum
	VMOVUPS (AX), X4
	VFMADD231PS (BX), X4, X0
	VFMADD231PS (CX), X4, X2

dot_sum:
	VHADDPS X0, X0, X0
	VHADDPS X0, X0, X0
	VHADDPS X2, X2, X2
	VHADDPS X2, X2, X2
	VMOVSS X0, (SI)
	VMOVSS X2, 4(SI)
	VZEROUPPER
	RET
