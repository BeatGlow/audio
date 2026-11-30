//go:build arm64 && !purego

#include "textflag.h"

// The scalar register holds the pending prediction for the current sample.
// Vector lane j holds an incomplete sum for the sample j+1 positions ahead.
// After restoring the sample, multiply it by the first coefficient in
// scalar registers. Shift the future sums and update them with the remaining
// coefficients in vector lanes. Each sample is bounds-checked before reuse.
TEXT ·restoreTranspose4ARM64(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, transposeValid4
	VEOR V31.B16, V31.B16, V31.B16
	VLD1 (R2), [V0.D2, V1.D2]
	VLD1 (R3), [V8.S4]
transposeLoop4:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V31.B16, V1.B16, V1.B16
	ASR R4, R8, R8
	MOVD (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS transposeInvalid4
	MOVD.P R8, 8(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE transposeLoop4
transposeValid4:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
transposeInvalid4:
	MOVB ZR, valid+72(FP)
	RET

TEXT ·restoreTranspose8ARM64(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, transposeValid8
	VEOR V31.B16, V31.B16, V31.B16
	VLD1 (R2), [V0.D2, V1.D2, V2.D2, V3.D2]
	VLD1 (R3), [V8.S4, V9.S4]
transposeLoop8:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V2.B16, V1.B16, V1.B16
	VEXT $8, V3.B16, V2.B16, V2.B16
	VEXT $8, V31.B16, V3.B16, V3.B16
	ASR R4, R8, R8
	MOVD (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS transposeInvalid8
	MOVD.P R8, 8(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	VSMLAL V11.S2, V9.S2, V2.D2
	VSMLAL2 V11.S4, V9.S4, V3.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE transposeLoop8
transposeValid8:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
transposeInvalid8:
	MOVB ZR, valid+72(FP)
	RET

TEXT ·restoreTranspose12ARM64(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, transposeValid12
	VEOR V31.B16, V31.B16, V31.B16
	VLD1.P 64(R2), [V0.D2, V1.D2, V2.D2, V3.D2]
	VLD1 (R2), [V4.D2, V5.D2]
	VLD1 (R3), [V8.S4, V9.S4, V10.S4]
transposeLoop12:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V2.B16, V1.B16, V1.B16
	VEXT $8, V3.B16, V2.B16, V2.B16
	VEXT $8, V4.B16, V3.B16, V3.B16
	VEXT $8, V5.B16, V4.B16, V4.B16
	VEXT $8, V31.B16, V5.B16, V5.B16
	ASR R4, R8, R8
	MOVD (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS transposeInvalid12
	MOVD.P R8, 8(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	VSMLAL V11.S2, V9.S2, V2.D2
	VSMLAL2 V11.S4, V9.S4, V3.D2
	VSMLAL V11.S2, V10.S2, V4.D2
	VSMLAL2 V11.S4, V10.S4, V5.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE transposeLoop12
transposeValid12:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
transposeInvalid12:
	MOVB ZR, valid+72(FP)
	RET

// Direct int32 residual and PCM storage.

TEXT ·restoreTranspose4ARM64x32(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, x32transposeValid4
	VEOR V31.B16, V31.B16, V31.B16
	VLD1 (R2), [V0.D2, V1.D2]
	VLD1 (R3), [V8.S4]
x32transposeLoop4:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V31.B16, V1.B16, V1.B16
	ASR R4, R8, R8
	MOVW (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS x32transposeInvalid4
	MOVW.P R8, 4(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE x32transposeLoop4
x32transposeValid4:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
x32transposeInvalid4:
	MOVB ZR, valid+72(FP)
	RET

TEXT ·restoreTranspose8ARM64x32(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, x32transposeValid8
	VEOR V31.B16, V31.B16, V31.B16
	VLD1 (R2), [V0.D2, V1.D2, V2.D2, V3.D2]
	VLD1 (R3), [V8.S4, V9.S4]
x32transposeLoop8:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V2.B16, V1.B16, V1.B16
	VEXT $8, V3.B16, V2.B16, V2.B16
	VEXT $8, V31.B16, V3.B16, V3.B16
	ASR R4, R8, R8
	MOVW (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS x32transposeInvalid8
	MOVW.P R8, 4(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	VSMLAL V11.S2, V9.S2, V2.D2
	VSMLAL2 V11.S4, V9.S4, V3.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE x32transposeLoop8
x32transposeValid8:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
x32transposeInvalid8:
	MOVB ZR, valid+72(FP)
	RET

TEXT ·restoreTranspose12ARM64x32(SB), NOSPLIT, $0-73
	MOVD residuals_base+0(FP), R0
	MOVD residuals_len+8(FP), R1
	MOVD pending+24(FP), R2
	MOVD coefficients+32(FP), R3
	MOVD shift+40(FP), R4
	MOVD limit+48(FP), R5
	MOVD first+56(FP), R11
	MOVD initial+64(FP), R8
	LSL $1, R5, R6
	CBZ R1, x32transposeValid12
	VEOR V31.B16, V31.B16, V31.B16
	VLD1.P 64(R2), [V0.D2, V1.D2, V2.D2, V3.D2]
	VLD1 (R2), [V4.D2, V5.D2]
	VLD1 (R3), [V8.S4, V9.S4, V10.S4]
x32transposeLoop12:
	VMOV V0.D[0], R10
	VEXT $8, V1.B16, V0.B16, V0.B16
	VEXT $8, V2.B16, V1.B16, V1.B16
	VEXT $8, V3.B16, V2.B16, V2.B16
	VEXT $8, V4.B16, V3.B16, V3.B16
	VEXT $8, V5.B16, V4.B16, V4.B16
	VEXT $8, V31.B16, V5.B16, V5.B16
	ASR R4, R8, R8
	MOVW (R0), R7
	ADD R7, R8, R8
	ADD R5, R8, R9
	CMP R6, R9
	BHS x32transposeInvalid12
	MOVW.P R8, 4(R0)
	MUL R11, R8, R12
	ADD R10, R12, R12
	VDUP R8, V11.S4
	VSMLAL V11.S2, V8.S2, V0.D2
	VSMLAL2 V11.S4, V8.S4, V1.D2
	VSMLAL V11.S2, V9.S2, V2.D2
	VSMLAL2 V11.S4, V9.S4, V3.D2
	VSMLAL V11.S2, V10.S2, V4.D2
	VSMLAL2 V11.S4, V10.S4, V5.D2
	MOVD R12, R8
	SUBS $1, R1, R1
	BNE x32transposeLoop12
x32transposeValid12:
	MOVD $1, R7
	MOVB R7, valid+72(FP)
	RET
x32transposeInvalid12:
	MOVB ZR, valid+72(FP)
	RET
