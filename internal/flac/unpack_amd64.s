//go:build amd64 && !purego

#include "textflag.h"

// The shuffle masks lay out each input sample in the high bits of a little-endian
// 32-bit lane. The arithmetic shifts convert them to signed int32 samples.
DATA ·unpack16Low<>+0(SB)/8, $0x0203808000018080
DATA ·unpack16Low<>+8(SB)/8, $0x0607808004058080
GLOBL ·unpack16Low<>(SB), RODATA|NOPTR, $16
DATA ·unpack16High<>+0(SB)/8, $0x0a0b808008098080
DATA ·unpack16High<>+8(SB)/8, $0x0e0f80800c0d8080
GLOBL ·unpack16High<>(SB), RODATA|NOPTR, $16

// dst has a positive multiple of eight samples and src has two bytes per sample.
TEXT ·unpack16Vector(SB), NOSPLIT, $0-48
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ dst_len+8(FP), CX
	MOVOU ·unpack16Low<>(SB), X2
	MOVOU ·unpack16High<>(SB), X3
loop16:
	MOVOU (SI), X0
	MOVO X0, X1
	PSHUFB X2, X0
	PSHUFB X3, X1
	PSRAL $16, X0
	PSRAL $16, X1
	MOVOU X0, (DI)
	MOVOU X1, 16(DI)
	ADDQ $16, SI
	ADDQ $32, DI
	SUBQ $8, CX
	JNZ loop16
	RET

DATA ·unpack24Mask<>+0(SB)/8, $0x0304058000010280
DATA ·unpack24Mask<>+8(SB)/8, $0x090a0b8006070880
GLOBL ·unpack24Mask<>(SB), RODATA|NOPTR, $16

// dst has a positive multiple of four samples. src has at least four readable
// bytes past those samples for the last vector load.
TEXT ·unpack24Vector(SB), NOSPLIT, $0-48
	MOVQ dst_base+0(FP), DI
	MOVQ src_base+24(FP), SI
	MOVQ dst_len+8(FP), CX
	MOVOU ·unpack24Mask<>(SB), X1
loop24:
	MOVOU (SI), X0
	PSHUFB X1, X0
	PSRAL $8, X0
	MOVOU X0, (DI)
	ADDQ $12, SI
	ADDQ $16, DI
	SUBQ $4, CX
	JNZ loop24
	RET
