//go:build arm64 && !purego

#include "textflag.h"

// Each iteration restores four stereo frames in place, with the same wrapping
// multiply and signed shifts as the Go implementation.
TEXT ·unmixNEON(SB), NOSPLIT, $0-36
	MOVD left+0(FP), R0
	MOVD right+8(FP), R1
	MOVD count+16(FP), R2
	MOVW widthShift+24(FP), R3
	MOVW mixBits+28(FP), R4
	NEG R3, R5
	NEG R4, R4
	MOVW mixRes+32(FP), R6
	WORD $0x4e040c62 // DUP V2.4S, W3
	WORD $0x4e040ca3 // DUP V3.4S, W5
	WORD $0x4e040c84 // DUP V4.4S, W4
	WORD $0x4e040cc5 // DUP V5.4S, W6

loop:
	VLD1 (R0), [V0.S4]
	VLD1 (R1), [V1.S4]
	WORD $0x4ea59c26 // MUL V6.4S, V1.4S, V5.4S
	WORD $0x4ea444c6 // SSHL V6.4S, V6.4S, V4.4S
	VADD V1.S4, V0.S4, V0.S4
	VSUB V6.S4, V0.S4, V0.S4
	VSUB V1.S4, V0.S4, V1.S4
	WORD $0x4ea24400 // SSHL V0.4S, V0.4S, V2.4S
	WORD $0x4ea24421 // SSHL V1.4S, V1.4S, V2.4S
	WORD $0x4ea34400 // SSHL V0.4S, V0.4S, V3.4S
	WORD $0x4ea34421 // SSHL V1.4S, V1.4S, V3.4S
	VST1.P [V0.S4], 16(R0)
	VST1.P [V1.S4], 16(R1)
	SUBS $4, R2, R2
	BNE loop
	RET
