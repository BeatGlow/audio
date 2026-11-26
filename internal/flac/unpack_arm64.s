//go:build arm64 && !purego

#include "textflag.h"

// dst has a positive multiple of eight samples and src has two bytes per sample.
TEXT ·unpack16Vector(SB), NOSPLIT, $0-48
	MOVD dst_base+0(FP), R0
	MOVD src_base+24(FP), R1
	MOVD dst_len+8(FP), R2
loop16:
	VLD1.P 16(R1), [V0.B16]
	VREV16 V0.B16, V0.B16
	VSSHLL $0, V0.H4, V1.S4
	VSSHLL2 $0, V0.H8, V2.S4
	VST1.P [V1.S4, V2.S4], 32(R0)
	SUBS $8, R2
	BNE loop16
	RET

// Each lane receives a zero byte followed by the sample bytes in little-endian
// order. An arithmetic right shift then sign-extends the original 24 bits.
DATA ·unpack24Indices<>+0(SB)/8, $0x030405ff000102ff
DATA ·unpack24Indices<>+8(SB)/8, $0x090a0bff060708ff
GLOBL ·unpack24Indices<>(SB), RODATA|NOPTR, $16

// dst has a positive multiple of four samples. src has at least four readable
// bytes past those samples for the last vector load.
TEXT ·unpack24Vector(SB), NOSPLIT, $0-48
	MOVD dst_base+0(FP), R0
	MOVD src_base+24(FP), R1
	MOVD dst_len+8(FP), R2
	MOVD $·unpack24Indices<>(SB), R3
	VLD1 (R3), [V2.B16]
loop24:
	VLD1 (R1), [V0.B16]
	ADD $12, R1
	VTBL V2.B16, [V0.B16], V1.B16
	VSSHR $8, V1.S4, V1.S4
	VST1.P [V1.S4], 16(R0)
	SUBS $4, R2
	BNE loop24
	RET
