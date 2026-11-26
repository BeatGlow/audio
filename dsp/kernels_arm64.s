//go:build !purego

#include "textflag.h"

// Four independent complex butterflies per vector.
TEXT ·butterfliesNEON(SB), NOSPLIT, $0-56
	MOVD lowR+0(FP), R0
	MOVD lowI+8(FP), R1
	MOVD highR+16(FP), R2
	MOVD highI+24(FP), R3
	MOVD twiddleR+32(FP), R4
	MOVD twiddleI+40(FP), R5
	MOVD groups+48(FP), R6

fft_loop:
	VLD1 (R0), [V0.S4]
	VLD1 (R1), [V1.S4]
	VLD1 (R2), [V2.S4]
	VLD1 (R3), [V3.S4]
	VLD1.P 16(R4), [V4.S4]
	VLD1.P 16(R5), [V5.S4]

	VFMUL V4.S4, V2.S4, V6.S4
	VFMUL V5.S4, V3.S4, V7.S4
	VFSUB V7.S4, V6.S4, V6.S4
	VFMUL V4.S4, V3.S4, V7.S4
	VFMUL V5.S4, V2.S4, V8.S4
	VFADD V8.S4, V7.S4, V7.S4

	VFSUB V6.S4, V0.S4, V2.S4
	VFSUB V7.S4, V1.S4, V3.S4
	VFADD V6.S4, V0.S4, V0.S4
	VFADD V7.S4, V1.S4, V1.S4
	VST1.P [V0.S4], 16(R0)
	VST1.P [V1.S4], 16(R1)
	VST1.P [V2.S4], 16(R2)
	VST1.P [V3.S4], 16(R3)

	SUBS $1, R6
	BNE fft_loop
	RET

// Each vector accumulates two stereo frames. Sum the even and odd
// lanes separately so left and right remain independent.
TEXT ·convolveNEON(SB), NOSPLIT, $0-32
	MOVD samples+0(FP), R0
	MOVD weights+8(FP), R1
	MOVD dst+16(FP), R2
	MOVD pairs+24(FP), R3
	VEOR V0.B16, V0.B16, V0.B16
	LSR $2, R3, R4
	AND $3, R3
	CBZ R4, fir_tail
	VEOR V9.B16, V9.B16, V9.B16
	VEOR V10.B16, V10.B16, V10.B16
	VEOR V11.B16, V11.B16, V11.B16

fir_loop_four:
	VLD1.P 64(R0), [V1.S4, V2.S4, V3.S4, V4.S4]
	VLD1.P 64(R1), [V5.S4, V6.S4, V7.S4, V8.S4]
	VFMLA V5.S4, V1.S4, V0.S4
	VFMLA V6.S4, V2.S4, V9.S4
	VFMLA V7.S4, V3.S4, V10.S4
	VFMLA V8.S4, V4.S4, V11.S4
	SUBS $1, R4
	BNE fir_loop_four
	VFADD V9.S4, V0.S4, V0.S4
	VFADD V11.S4, V10.S4, V10.S4
	VFADD V10.S4, V0.S4, V0.S4

fir_tail:
	CBZ R3, fir_sum
fir_loop:
	VLD1.P 16(R0), [V1.S4]
	VLD1.P 16(R1), [V2.S4]
	VFMLA V2.S4, V1.S4, V0.S4
	SUBS $1, R3
	BNE fir_loop

fir_sum:
	VEXT $8, V0.B16, V0.B16, V1.B16
	VFADD V1.S4, V0.S4, V0.S4
	VST1 [V0.D1], (R2)
	RET

// Accumulate eight interleaved float32 stereo frames per NEON iteration.
// Four independent accumulators keep FMLA latency off the critical path.
TEXT ·rmsPowerNEON(SB), NOSPLIT, $0-24
	MOVD samples+0(FP), R0
	MOVD pairs+8(FP), R1
	MOVD dst+16(FP), R2
	VEOR V0.B16, V0.B16, V0.B16
	VEOR V1.B16, V1.B16, V1.B16
	VEOR V2.B16, V2.B16, V2.B16
	VEOR V3.B16, V3.B16, V3.B16

rms_loop:
	VLD1.P 64(R0), [V4.S4, V5.S4, V6.S4, V7.S4]
	VFMLA V4.S4, V4.S4, V0.S4
	VFMLA V5.S4, V5.S4, V1.S4
	VFMLA V6.S4, V6.S4, V2.S4
	VFMLA V7.S4, V7.S4, V3.S4
	SUBS $1, R1
	BNE rms_loop

	VFADD V1.S4, V0.S4, V0.S4
	VFADD V3.S4, V2.S4, V2.S4
	VFADD V2.S4, V0.S4, V0.S4
	VEXT $8, V0.B16, V0.B16, V1.B16
	VFADD V1.S4, V0.S4, V0.S4
	VST1 [V0.D1], (R2)
	RET
