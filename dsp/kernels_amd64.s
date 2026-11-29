//go:build !purego

#include "textflag.h"

// Count is a power of two, at least four. The smallest stage uses
// a 128-bit vector. All other stages use eight butterflies per vector.
#define BUTTERFLIES(LOW_R, LOW_I, HIGH_R, HIGH_I, WR, WI, TR, TI, SCRATCH) \
	VMOVUPS (AX)(DI*4), LOW_R; \
	VMOVUPS (BX)(DI*4), LOW_I; \
	VMOVUPS (CX)(DI*4), HIGH_R; \
	VMOVUPS (DX)(DI*4), HIGH_I; \
	VMOVUPS (SI)(DI*4), WR; \
	VMOVUPS (R8)(DI*4), WI; \
	VMULPS WR, HIGH_R, TR; \
	VMULPS WI, HIGH_I, SCRATCH; \
	VSUBPS SCRATCH, TR, TR; \
	VMULPS WR, HIGH_I, TI; \
	VMULPS WI, HIGH_R, SCRATCH; \
	VADDPS SCRATCH, TI, TI; \
	VSUBPS TR, LOW_R, HIGH_R; \
	VSUBPS TI, LOW_I, HIGH_I; \
	VADDPS TR, LOW_R, LOW_R; \
	VADDPS TI, LOW_I, LOW_I; \
	VMOVUPS LOW_R, (AX)(DI*4); \
	VMOVUPS LOW_I, (BX)(DI*4); \
	VMOVUPS HIGH_R, (CX)(DI*4); \
	VMOVUPS HIGH_I, (DX)(DI*4)

TEXT ·butterfliesAVX(SB), NOSPLIT, $0-56
	MOVQ lowR+0(FP), AX
	MOVQ lowI+8(FP), BX
	MOVQ highR+16(FP), CX
	MOVQ highI+24(FP), DX
	MOVQ twiddleR+32(FP), SI
	MOVQ twiddleI+40(FP), R8
	MOVQ count+48(FP), R9
	XORQ DI, DI
	CMPQ R9, $4
	JE four_butterflies

fft_loop:
	BUTTERFLIES(Y0, Y1, Y2, Y3, Y4, Y5, Y6, Y7, Y8)
	ADDQ $8, DI
	CMPQ DI, R9
	JB fft_loop
	VZEROUPPER
	RET

four_butterflies:
	BUTTERFLIES(X0, X1, X2, X3, X4, X5, X6, X7, X8)
	RET

// Each 256-bit vector holds four stereo frames. Four accumulators keep
// FMA latencies from serializing the loop. The final two lanes hold L/R.
TEXT ·convolveFMA(SB), NOSPLIT, $0-32
	MOVQ samples+0(FP), AX
	MOVQ weights+8(FP), BX
	MOVQ dst+16(FP), CX
	MOVQ frames+24(FP), DX
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3

	CMPQ DX, $16
	JB fir_tail
fir_loop:
	VMOVUPS (AX), Y4
	VMOVUPS 32(AX), Y5
	VMOVUPS 64(AX), Y6
	VMOVUPS 96(AX), Y7
	VFMADD231PS (BX), Y4, Y0
	VFMADD231PS 32(BX), Y5, Y1
	VFMADD231PS 64(BX), Y6, Y2
	VFMADD231PS 96(BX), Y7, Y3
	ADDQ $128, AX
	ADDQ $128, BX
	SUBQ $16, DX
	CMPQ DX, $16
	JAE fir_loop
	VADDPS Y1, Y0, Y0
	VADDPS Y3, Y2, Y2
	VADDPS Y2, Y0, Y0

fir_tail:
	CMPQ DX, $4
	JB fir_reduce
fir_loop_four:
	VMOVUPS (AX), Y4
	VFMADD231PS (BX), Y4, Y0
	ADDQ $32, AX
	ADDQ $32, BX
	SUBQ $4, DX
	CMPQ DX, $4
	JAE fir_loop_four

fir_reduce:
	VEXTRACTF128 $1, Y0, X1
	VADDPS X1, X0, X0
	TESTQ DX, DX
	JZ fir_sum
	VMOVUPS (AX), X4
	VFMADD231PS (BX), X4, X0

fir_sum:
	VSHUFPS $0x4e, X0, X0, X1
	VADDPS X1, X0, X0
	VMOVSD X0, (CX)
	VZEROUPPER
	RET

// Accumulate sixteen interleaved float32 stereo frames per AVX iteration.
TEXT ·rmsPowerAVX(SB), NOSPLIT, $0-24
	MOVQ samples+0(FP), AX
	MOVQ frames+8(FP), DX
	MOVQ dst+16(FP), CX
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3

rms_loop:
	VMOVUPS (AX), Y4
	VMULPS Y4, Y4, Y4
	VADDPS Y4, Y0, Y0
	VMOVUPS 32(AX), Y4
	VMULPS Y4, Y4, Y4
	VADDPS Y4, Y1, Y1
	VMOVUPS 64(AX), Y4
	VMULPS Y4, Y4, Y4
	VADDPS Y4, Y2, Y2
	VMOVUPS 96(AX), Y4
	VMULPS Y4, Y4, Y4
	VADDPS Y4, Y3, Y3
	ADDQ $128, AX
	SUBQ $16, DX
	JNZ rms_loop

	VADDPS Y1, Y0, Y0
	VADDPS Y3, Y2, Y2
	VADDPS Y2, Y0, Y0
	VEXTRACTF128 $1, Y0, X1
	VADDPS X1, X0, X0
	VSHUFPS $0x4e, X0, X0, X1
	VADDPS X1, X0, X0
	VMOVSD X0, (CX)
	VZEROUPPER
	RET
