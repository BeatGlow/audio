//go:build arm64 && !purego

#include "textflag.h"

// func addNEON(dst, a, b []int32)
TEXT ·addNEON(SB), NOSPLIT, $0-72
    MOVD dst_base+0(FP), R0
    MOVD dst_len+8(FP), R3
    MOVD a_base+24(FP), R1
    MOVD b_base+48(FP), R2

    LSR $2, R3, R4
    CBZ R4, add_neon_remainder

add_neon_loop4:
    VLD1.P 16(R1), [V0.S4]
    VLD1.P 16(R2), [V1.S4]
    WORD $0x4EA18402           // ADD V2.4S, V0.4S, V1.4S
    VST1.P [V2.S4], 16(R0)
    SUB $1, R4
    CBNZ R4, add_neon_loop4

add_neon_remainder:
    AND $3, R3
    CBZ R3, add_neon_done

add_neon_loop1:
    MOVW (R1), R5
    MOVW (R2), R6
    ADDW R6, R5, R5
    MOVW R5, (R0)
    ADD $4, R1
    ADD $4, R2
    ADD $4, R0
    SUB $1, R3
    CBNZ R3, add_neon_loop1

add_neon_done:
    RET

// func subNEON(dst, a, b []int32)
TEXT ·subNEON(SB), NOSPLIT, $0-72
    MOVD dst_base+0(FP), R0
    MOVD dst_len+8(FP), R3
    MOVD a_base+24(FP), R1
    MOVD b_base+48(FP), R2

    LSR $2, R3, R4
    CBZ R4, sub_neon_remainder

sub_neon_loop4:
    VLD1.P 16(R1), [V0.S4]
    VLD1.P 16(R2), [V1.S4]
    WORD $0x6EA18402           // SUB V2.4S, V0.4S, V1.4S
    VST1.P [V2.S4], 16(R0)
    SUB $1, R4
    CBNZ R4, sub_neon_loop4

sub_neon_remainder:
    AND $3, R3
    CBZ R3, sub_neon_done

sub_neon_loop1:
    MOVW (R1), R5
    MOVW (R2), R6
    SUBW R6, R5, R5
    MOVW R5, (R0)
    ADD $4, R1
    ADD $4, R2
    ADD $4, R0
    SUB $1, R3
    CBNZ R3, sub_neon_loop1

sub_neon_done:
    RET

// func midSideDecodeNEON(left, right, mid, side []int32)
// sum = (mid<<1)|(side&1); left = (sum+side)>>1; right = (sum-side)>>1
TEXT ·midSideDecodeNEON(SB), NOSPLIT, $0-96
    MOVD left_base+0(FP), R0
    MOVD left_len+8(FP), R3
    MOVD right_base+24(FP), R1
    MOVD mid_base+48(FP), R2
    MOVD side_base+72(FP), R5

    LSR $2, R3, R4
    CBZ R4, msd_neon_remainder
    WORD $0x4F000424           // MOVI V4.4S, #0x1   (per-lane parity mask)

msd_neon_loop4:
    VLD1.P 16(R2), [V0.S4]     // mid
    VLD1.P 16(R5), [V1.S4]     // side
    WORD $0x4F215402           // SHL V2.4S, V0.4S, #1        (mid << 1)
    WORD $0x4E241C23           // AND V3.16B, V1.16B, V4.16B  (side & 1)
    WORD $0x4EA31C42           // ORR V2.16B, V2.16B, V3.16B  (sum)
    WORD $0x4EA18445           // ADD V5.4S, V2.4S, V1.4S     (sum + side)
    WORD $0x4F3F04A5           // SSHR V5.4S, V5.4S, #1       (left)
    VST1.P [V5.S4], 16(R0)
    WORD $0x6EA18446           // SUB V6.4S, V2.4S, V1.4S     (sum - side)
    WORD $0x4F3F04C6           // SSHR V6.4S, V6.4S, #1       (right)
    VST1.P [V6.S4], 16(R1)
    SUB $1, R4
    CBNZ R4, msd_neon_loop4

msd_neon_remainder:
    AND $3, R3
    CBZ R3, msd_neon_done

msd_neon_loop1:
    MOVW (R2), R6              // mid
    MOVW (R5), R7             // side
    LSLW $1, R6, R8           // mid << 1
    ANDW $1, R7, R9           // side & 1
    ORRW R9, R8, R8           // sum
    ADDW R7, R8, R10
    ASRW $1, R10, R10         // (sum+side)>>1
    MOVW R10, (R0)            // left
    SUBW R7, R8, R11
    ASRW $1, R11, R11         // (sum-side)>>1
    MOVW R11, (R1)            // right
    ADD $4, R2
    ADD $4, R5
    ADD $4, R0
    ADD $4, R1
    SUB $1, R3
    CBNZ R3, msd_neon_loop1

msd_neon_done:
    RET

// func cumsumNEON(a []int32)
// In-place inclusive prefix sum: a[i] += a[i-1] for i in 1..n-1 (a[0] kept).
// This is the order-1 fixed-predictor restore and the building block the
// Restore1..Restore4 wrappers compose. Each .4S block computes a standalone
// 4-element inclusive prefix sum (two zero-filled EXT shift-adds), adds the
// running total of earlier blocks, then broadcasts its last lane as the next
// block's running total. The scalar tail reads the previous cumulative value
// from memory, so it needs no vector carry. EXT/DUP/MOVI and ADD .4S are
// hand-encoded as WORD (the Go assembler lacks these mnemonics); the trailing
// comment is the decoded form, cross-checked by asmcheck_test.go.
TEXT ·cumsumNEON(SB), NOSPLIT, $0-24
    MOVD a_base+0(FP), R0
    MOVD a_len+8(FP), R3

    LSR $2, R3, R4             // R4 = n / 4 (block count; >=1, dispatch gates n>=4)
    CBZ R4, cumsum_neon_remainder

    WORD $0x4F000407           // MOVI V7.4S, #0x0   (zero source for the EXT shifts)
    WORD $0x4F000408           // MOVI V8.4S, #0x0   (running carry = 0)

cumsum_neon_loop4:
    VLD1 (R0), [V0.S4]         // block [x0, x1, x2, x3]
    WORD $0x6E0060E1           // EXT V1.16B, V7.16B, V0.16B, #12   ([0, x0, x1, x2])
    WORD $0x4EA18400           // ADD V0.4S, V0.4S, V1.4S
    WORD $0x6E0040E1           // EXT V1.16B, V7.16B, V0.16B, #8    ([0, 0, y0, y1])
    WORD $0x4EA18400           // ADD V0.4S, V0.4S, V1.4S   (4-elem inclusive prefix)
    WORD $0x4EA88400           // ADD V0.4S, V0.4S, V8.4S   (+ carry from earlier blocks)
    VST1 [V0.S4], (R0)
    WORD $0x4E1C0408           // DUP V8.4S, V0.S[3]        (carry = last lane)
    ADD $16, R0
    SUB $1, R4
    CBNZ R4, cumsum_neon_loop4

cumsum_neon_remainder:
    AND $3, R3
    CBZ R3, cumsum_neon_done

    MOVW -4(R0), R5            // carry = previous cumulative value from memory

cumsum_neon_loop1:
    MOVW (R0), R6
    ADDW R5, R6, R6
    MOVW R6, (R0)
    MOVW R6, R5
    ADD $4, R0
    SUB $1, R3
    CBNZ R3, cumsum_neon_loop1

cumsum_neon_done:
    RET

// func lpcRestoreNEON(out, residual, rcoeffs []int32, shift uint)
// Quantized-LPC decode recurrence:
//
//	out[i] = residual[i] + int32((Σ_j coeffs[j]*out[i-1-j]) >> shift)
//
// Serial across i, so only the per-output tap dot product is vectorized. The
// caller passes rcoeffs (coeffs reversed), so the ascending window out[i-order..]
// and rcoeffs line up. The newest scalarTaps taps (which include the just-stored
// out[i-1]) are summed scalar to keep them on forwardable narrow loads; the
// oldest vecTaps (a multiple of 4) are widened (SMLAL/SMLAL2) into int64
// accumulators, summed (ADD.2D), and folded to a scalar (ADDP). scalarTaps =
// ((order+2) & 3) + 2 keeps the newest 2..5 taps scalar. The dispatch gates order
// in [max(minNEONRestoreOrder, maxScalarRestoreOrder+1), 32] and n-order >= 1.
TEXT ·lpcRestoreNEON(SB), NOSPLIT, $0-80
    MOVD out_base+0(FP), R5
    MOVD out_len+8(FP), R4           // n
    MOVD residual_base+24(FP), R1
    MOVD rcoeffs_base+48(FP), R2
    MOVD rcoeffs_len+56(FP), R3      // order
    MOVD shift+72(FP), R6

    // warm-up: out[0:order] = residual[0:order]
    MOVD R5, R10
    MOVD R1, R11
    MOVD R3, R9
lpcdec_neon_warmup:
    MOVW.P 4(R11), R12
    MOVW.P R12, 4(R10)
    SUB $1, R9
    CBNZ R9, lpcdec_neon_warmup

    LSL $2, R4, R10
    ADD R5, R10, R0                  // R0 = &out[n] (end sentinel)
    MOVD R5, R7                      // R7 = &out[i-order] (window base, i=order -> &out[0])
    LSL $2, R3, R10
    ADD R5, R10, R5                  // R5 = &out[order]
    ADD R1, R10, R1                  // R1 = &residual[order]
    // scalarTaps = ((order+2) & 3) + 2 ; vecTaps = order - scalarTaps ; numVec = vecTaps/4
    ADD $2, R3, R10
    AND $3, R10, R10
    ADD $2, R10, R10                 // scalarTaps (2..5)
    SUB R10, R3, R8                  // vecTaps (multiple of 4)
    LSR $2, R8, R8                   // R8 = numVec

lpcdec_neon_out:
    CMP R0, R5
    BHS lpcdec_neon_done
    WORD $0x6f00e400                 // MOVI V0.2D, #0x0   (acc_lo)
    WORD $0x6f00e401                 // MOVI V1.2D, #0x0   (acc_hi)
    MOVD R7, R10                     // window ptr = &out[i-order]
    MOVD R2, R11                     // rcoeffs ptr
    MOVD R8, R13                     // groups remaining = numVec
    CBZ R13, lpcdec_neon_reduce
lpcdec_neon_vec:
    VLD1.P 16(R10), [V2.S4]          // W = out[i-order + g*4 ..]
    VLD1.P 16(R11), [V3.S4]          // rcoeffs[g*4 ..]
    WORD $0x0ea38040                 // SMLAL V0.2D, V2.2S, V3.2S
    WORD $0x4ea38041                 // SMLAL2 V1.2D, V2.4S, V3.4S
    SUB $1, R13
    CBNZ R13, lpcdec_neon_vec
lpcdec_neon_reduce:
    WORD $0x4ee18400                 // ADD V0.2D, V0.2D, V1.2D
    WORD $0x5ef1b800                 // ADDP D0, V0.2D
    FMOVD F0, R12                    // R12 = vector partial sum (int64)
    // scalar leftover taps: R10/R11 already advanced to tap = vecTaps
lpcdec_neon_rem:
    CMP R5, R10
    BHS lpcdec_neon_pred
    MOVW.P 4(R10), R13               // out[i-order+k]
    MOVW.P 4(R11), R9                // rcoeffs[k]
    MUL R13, R9, R13
    ADD R13, R12, R12                // acc += rcoeffs[k]*out[i-order+k]
    B   lpcdec_neon_rem
lpcdec_neon_pred:
    ASR R6, R12, R12                 // pred = acc >> shift (arithmetic)
    MOVW (R1), R13                   // residual[i]
    ADDW R12, R13, R13               // + pred
    MOVW.P R13, 4(R5)                // out[i]
    ADD $4, R1                       // &residual[i]++
    ADD $4, R7                       // window base++
    B   lpcdec_neon_out

lpcdec_neon_done:
    RET

// func minMaxNEON(res []int32) (minVal, maxVal int32)
// Signed int32 min and max over res in one pass. The dispatch gates len(res) >=
// 4, so at least one full 4-element (.4S) block exists: the min and max
// accumulators start from block 0 and fold the remaining full blocks with
// SMIN/SMAX, then SMINV/SMAXV reduce each accumulator across its 4 lanes to a
// scalar and a scalar tail folds the (n mod 4) remainder. SMIN/SMAX/SMINV/SMAXV
// have no Go assembler mnemonic, so they are hand-encoded WORD directives (the
// trailing comment is the decoded form, cross-checked by asmcheck_test.go).
// Every compare is signed, matching minMaxGo exactly.
TEXT ·minMaxNEON(SB), NOSPLIT, $0-32
    MOVD res_base+0(FP), R2
    MOVD res_len+8(FP), R3
    LSR  $2, R3, R4                  // R4 = full 4-element blocks (>=1)
    VLD1 (R2), [V0.S4]               // V0 = block 0 (min acc), no advance
    VLD1.P 16(R2), [V1.S4]           // V1 = block 0 (max acc), advance to block 1
    SUB  $1, R4                      // blocks remaining after block 0
    CBZ  R4, mm_neon_reduce          // single block: accumulators hold it; R2 at tail
mm_neon_loop:
    VLD1.P 16(R2), [V2.S4]           // load block + advance
    WORD $0x4EA26C00                 // SMIN V0.4S, V0.4S, V2.4S
    WORD $0x4EA26421                 // SMAX V1.4S, V1.4S, V2.4S
    SUB  $1, R4
    CBNZ R4, mm_neon_loop

mm_neon_reduce:
    WORD $0x4EB1A803                 // SMINV S3, V0.4S
    WORD $0x4EB0A824                 // SMAXV S4, V1.4S
    FMOVS F3, R5                     // R5 = running min (low 32 = int32)
    FMOVS F4, R6                     // R6 = running max (low 32 = int32)

    // scalar tail: (n mod 4) residuals (R2 already at &res[fullBlocks*4])
    AND  $3, R3, R4
    CBZ  R4, mm_neon_done
mm_neon_tail:
    MOVW.P 4(R2), R7                 // r (sign-extended; low 32 = int32)
    CMPW R5, R7                      // (R7 - R5), signed 32-bit
    CSEL LT, R7, R5, R5             // R5 = min(r, R5)
    CMPW R6, R7
    CSEL GT, R7, R6, R6             // R6 = max(r, R6)
    SUB  $1, R4
    CBNZ R4, mm_neon_tail

mm_neon_done:
    MOVW R5, minVal+24(FP)
    MOVW R6, maxVal+28(FP)
    RET
