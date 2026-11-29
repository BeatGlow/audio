//go:build amd64 && !purego

#include "textflag.h"

// func addAVX2(dst, a, b []int32)
TEXT ·addAVX2(SB), NOSPLIT, $0-72
    MOVQ dst_base+0(FP), DX
    MOVQ dst_len+8(FP), CX
    MOVQ a_base+24(FP), SI
    MOVQ b_base+48(FP), DI

    MOVQ CX, AX
    SHRQ $3, AX
    JZ   add_remainder

add_loop8:
    VMOVDQU (SI), Y0
    VMOVDQU (DI), Y1
    VPADDD  Y1, Y0, Y2         // Y2 = a + b
    VMOVDQU Y2, (DX)
    ADDQ $32, SI
    ADDQ $32, DI
    ADDQ $32, DX
    DECQ AX
    JNZ  add_loop8

add_remainder:
    ANDQ $7, CX
    JZ   add_done

add_scalar:
    MOVL (SI), AX
    ADDL (DI), AX
    MOVL AX, (DX)
    ADDQ $4, SI
    ADDQ $4, DI
    ADDQ $4, DX
    DECQ CX
    JNZ  add_scalar

add_done:
    VZEROUPPER
    RET

// func subAVX2(dst, a, b []int32)
TEXT ·subAVX2(SB), NOSPLIT, $0-72
    MOVQ dst_base+0(FP), DX
    MOVQ dst_len+8(FP), CX
    MOVQ a_base+24(FP), SI
    MOVQ b_base+48(FP), DI

    MOVQ CX, AX
    SHRQ $3, AX
    JZ   sub_remainder

sub_loop8:
    VMOVDQU (SI), Y0
    VMOVDQU (DI), Y1
    VPSUBD  Y1, Y0, Y2         // Y2 = a - b
    VMOVDQU Y2, (DX)
    ADDQ $32, SI
    ADDQ $32, DI
    ADDQ $32, DX
    DECQ AX
    JNZ  sub_loop8

sub_remainder:
    ANDQ $7, CX
    JZ   sub_done

sub_scalar:
    MOVL (SI), AX
    SUBL (DI), AX
    MOVL AX, (DX)
    ADDQ $4, SI
    ADDQ $4, DI
    ADDQ $4, DX
    DECQ CX
    JNZ  sub_scalar

sub_done:
    VZEROUPPER
    RET

// func midSideDecodeAVX2(left, right, mid, side []int32)
// sum = (mid<<1)|(side&1); left = (sum+side)>>1; right = (sum-side)>>1
TEXT ·midSideDecodeAVX2(SB), NOSPLIT, $0-96
    MOVQ left_base+0(FP), DX
    MOVQ left_len+8(FP), CX
    MOVQ right_base+24(FP), R8
    MOVQ mid_base+48(FP), SI
    MOVQ side_base+72(FP), DI

    MOVQ CX, AX
    SHRQ $3, AX
    JZ   msd_remainder

    VPCMPEQD Y4, Y4, Y4        // all ones
    VPSRLD   $31, Y4, Y4       // each lane = 1 (the parity mask)

msd_loop8:
    VMOVDQU (SI), Y0           // mid
    VMOVDQU (DI), Y1           // side
    VPSLLD  $1, Y0, Y2         // mid << 1
    VPAND   Y4, Y1, Y3         // side & 1
    VPOR    Y3, Y2, Y2         // sum = (mid<<1)|(side&1)
    VPADDD  Y1, Y2, Y5         // sum + side
    VPSRAD  $1, Y5, Y5         // left
    VMOVDQU Y5, (DX)
    VPSUBD  Y1, Y2, Y6         // sum - side
    VPSRAD  $1, Y6, Y6         // right
    VMOVDQU Y6, (R8)
    ADDQ $32, SI
    ADDQ $32, DI
    ADDQ $32, DX
    ADDQ $32, R8
    DECQ AX
    JNZ  msd_loop8

msd_remainder:
    ANDQ $7, CX
    JZ   msd_done

msd_scalar:
    MOVL (SI), AX              // mid
    MOVL (DI), BX              // side
    MOVL AX, R9
    SHLL $1, R9                // mid << 1
    MOVL BX, R10
    ANDL $1, R10               // side & 1
    ORL  R10, R9               // sum
    MOVL R9, AX
    ADDL BX, AX
    SARL $1, AX                // (sum+side)>>1
    MOVL AX, (DX)              // left
    MOVL R9, AX
    SUBL BX, AX
    SARL $1, AX                // (sum-side)>>1
    MOVL AX, (R8)              // right
    ADDQ $4, SI
    ADDQ $4, DI
    ADDQ $4, DX
    ADDQ $4, R8
    DECQ CX
    JNZ  msd_scalar

msd_done:
    VZEROUPPER
    RET

// func cumsumAVX2(a []int32)
// In-place inclusive prefix sum: a[i] += a[i-1] for i in 1..n-1 (a[0] kept).
// This is the order-1 fixed-predictor restore and the building block the
// Restore1..Restore4 wrappers compose. Each 256-bit block computes a standalone
// 8-element inclusive prefix sum (two within-128 shift-adds plus one cross-128
// carry), adds the running total of all earlier blocks, then broadcasts its own
// last lane as the running total for the next block. The scalar tail reads the
// previous cumulative value straight from memory, so it needs no vector carry.
TEXT ·cumsumAVX2(SB), NOSPLIT, $0-24
    MOVQ a_base+0(FP), DX
    MOVQ a_len+8(FP), CX

    MOVQ CX, AX
    SHRQ $3, AX                // AX = n / 8 (block count; >=1, dispatch gates n>=8)
    JZ   cumsum_remainder

    VPXOR Y3, Y3, Y3           // Y3 = running carry (total of earlier blocks) = 0

cumsum_loop8:
    VMOVDQU (DX), Y0           // block [x0..x7]
    VPSLLDQ $4, Y0, Y1         // shift each 128-bit half left 1 lane (zero fill)
    VPADDD  Y1, Y0, Y0         // partial within-128 prefix
    VPSLLDQ $8, Y0, Y1         // shift each 128-bit half left 2 lanes
    VPADDD  Y1, Y0, Y0         // low/high halves each hold a 4-elem prefix sum
    VPSHUFD $0xFF, Y0, Y2      // broadcast lane 3 of each half: low=[L3..], high=[H3..]
    VPERM2I128 $0x08, Y2, Y2, Y2 // low half -> 0, high half -> [L3,L3,L3,L3]
    VPADDD  Y2, Y0, Y0         // fold low-half total into high half: full 8-elem prefix
    VPADDD  Y3, Y0, Y0         // add carry accumulated from earlier blocks
    VMOVDQU Y0, (DX)
    VPSHUFD $0xFF, Y0, Y2      // high half = [lane7 x4]
    VPERM2I128 $0x11, Y2, Y2, Y3 // Y3 = [lane7 x8] = new running total
    ADDQ $32, DX
    DECQ AX
    JNZ  cumsum_loop8

cumsum_remainder:
    ANDQ $7, CX
    JZ   cumsum_done

    MOVL -4(DX), BX            // carry = previous cumulative value (a[i-1] in memory)

cumsum_scalar:
    MOVL (DX), AX
    ADDL BX, AX
    MOVL AX, (DX)
    MOVL AX, BX
    ADDQ $4, DX
    DECQ CX
    JNZ  cumsum_scalar

cumsum_done:
    VZEROUPPER
    RET

// func lpcRestoreAVX2(out, residual, rcoeffs []int32, shift uint)
// Quantized-LPC decode recurrence:
//
//	out[i] = residual[i] + int32((Σ_j coeffs[j]*out[i-1-j]) >> shift)
//
// Each out[i] feeds the next prediction, so this cannot vectorize across i; only
// the per-output tap dot product is vectorized. The caller passes rcoeffs, the
// coefficients reversed (rcoeffs[k] = coeffs[order-1-k]), so the window
// out[i-order..i-1] and rcoeffs line up as ascending contiguous loads:
// Σ_k rcoeffs[k]*out[i-order+k] = Σ_j coeffs[j]*out[i-1-j]. The oldest vecTaps
// taps are widened (VPMULDQ even/odd) into int64 accumulators and horizontally
// summed; the newest scalarTaps are added scalar.
//
// The split is not order mod 8: the newest samples out[i-1], out[i-2], ... were
// just written by this loop's narrow 4-byte stores, and a wide 32-byte vector
// load that overlaps a store still in the store buffer cannot forward and stalls
// for ~15 cycles every output. So scalarTaps = ((order+6) & 7) + 2 always keeps
// the newest 2..9 taps (which include out[i-1]) on forwardable scalar loads and
// leaves vecTaps = order - scalarTaps (a multiple of 8) for the vector loop,
// whose oldest samples have long since drained to L1. This is ~3x faster on the
// order-is-a-multiple-of-8 cases than a naive order/8 split.
// The dispatch gates order in [max(minLPCRestoreOrder, maxScalarRestoreOrder+1), 32] and n-order >= 1.
TEXT ·lpcRestoreAVX2(SB), NOSPLIT, $0-80
    MOVQ out_base+0(FP), R8
    MOVQ out_len+8(FP), R12          // n
    MOVQ residual_base+24(FP), SI
    MOVQ rcoeffs_base+48(FP), R9
    MOVQ rcoeffs_len+56(FP), R10      // order
    MOVQ shift+72(FP), CX

    // warm-up: out[0:order] = residual[0:order]
    XORQ AX, AX
lpcdec_warmup:
    MOVL (SI)(AX*4), DX
    MOVL DX, (R8)(AX*4)
    INCQ AX
    CMPQ AX, R10
    JL   lpcdec_warmup

    LEAQ (R8)(R10*4), DI             // DI = &out[i],          i = order
    MOVQ R8, BX                      // BX = &out[i-order],    = &out[0]
    LEAQ (SI)(R10*4), SI             // SI = &residual[i]
    LEAQ (R8)(R12*4), R8             // R8 = &out[n] (end sentinel; R12 still = n)

    // scalarTaps = ((order+6) & 7) + 2 ; vecTaps = order - scalarTaps ; numVec = vecTaps/8.
    // vecTaps = numVec*8, so the scalar leftover starts at tap numVec*8 (R13<<3).
    MOVQ R10, AX
    ADDQ $6, AX
    ANDQ $7, AX
    ADDQ $2, AX                      // AX = scalarTaps (2..9)
    MOVQ R10, R13
    SUBQ AX, R13                     // R13 = vecTaps (>=0, multiple of 8)
    SHRQ $3, R13                     // R13 = numVec

lpcdec_out:
    CMPQ DI, R8
    JGE  lpcdec_done
    VPXOR Y0, Y0, Y0                 // acc_even = 0
    VPXOR Y1, Y1, Y1                 // acc_odd  = 0
    XORQ R11, R11                    // byte offset into window/coeffs
    MOVQ R13, AX                     // groups remaining
    TESTQ AX, AX
    JZ   lpcdec_reduce
lpcdec_vec:
    VMOVDQU (BX)(R11*1), Y2          // W = out[i-order+gi*8 ..]
    VMOVDQU (R9)(R11*1), Y3          // C = rcoeffs[gi*8 ..]
    VPMULDQ Y3, Y2, Y5              // even lanes products
    VPADDQ  Y5, Y0, Y0
    VPSRLQ  $32, Y2, Y4             // odd int32 lanes into low halves
    VPSRLQ  $32, Y3, Y6
    VPMULDQ Y6, Y4, Y4             // odd lanes products
    VPADDQ  Y4, Y1, Y1
    ADDQ $32, R11
    DECQ AX
    JNZ  lpcdec_vec
lpcdec_reduce:
    VPADDQ Y1, Y0, Y0               // S = acc_even + acc_odd (int64x4)
    VEXTRACTI128 $1, Y0, X2         // high 128
    VPADDQ X2, X0, X0              // [s0,s1] = low2 + high2
    VPSHUFD $0xEE, X0, X2          // [s1,s1,..]
    VPADDQ X2, X0, X0             // low qword = s0 + s1
    MOVQ X0, AX                    // AX = vector partial sum (int64)
    // scalar leftover taps k = numVec*8 .. order-1
    MOVQ R13, DX
    SHLQ $3, DX                    // DX = k
lpcdec_rem:
    CMPQ DX, R10
    JGE  lpcdec_pred
    MOVLQSX (R9)(DX*4), R11        // rcoeffs[k]
    MOVLQSX (BX)(DX*4), CX         // out[i-order+k] (CX reloaded as shift below)
    IMULQ   CX, R11
    ADDQ    R11, AX
    INCQ    DX
    JMP     lpcdec_rem
lpcdec_pred:
    MOVQ shift+72(FP), CX          // CL = shift
    SARQ CX, AX                    // pred = sum >> shift (arithmetic)
    MOVL (SI), DX                  // residual[i]
    ADDL AX, DX                    // + pred (low 32)
    MOVL DX, (DI)                  // out[i]
    ADDQ $4, DI
    ADDQ $4, BX
    ADDQ $4, SI
    JMP  lpcdec_out

lpcdec_done:
    VZEROUPPER
    RET

// func minMaxAVX2(res []int32) (minVal, maxVal int32)
// Signed int32 min and max over res in one pass. The dispatch gates len(res) >=
// 8, so at least one full 8-element block exists: the min and max accumulators
// start from block 0 and fold the remaining full blocks with VPMINSD/VPMAXSD,
// then a horizontal reduce collapses the 8 lanes to a scalar and a scalar tail
// folds the (n mod 8) remainder. Every compare is signed (VPMINSD/VPMAXSD and
// the CMPL tail), so the int32 sign bit is honored exactly like minMaxGo.
TEXT ·minMaxAVX2(SB), NOSPLIT, $0-32
    MOVQ res_base+0(FP), R8
    MOVQ res_len+8(FP), CX           // n (>=8)
    MOVQ CX, R9
    SHRQ $3, R9                      // R9 = full 8-element blocks (>=1)
    VMOVDQU (R8), Y0                 // min acc = block 0
    VMOVDQU (R8), Y1                 // max acc = block 0
    MOVQ R9, AX                      // block counter
    DECQ AX                          // blocks remaining after block 0
    JZ   mm_reduce                   // single block: accumulators already hold it
    LEAQ 32(R8), SI                  // working res ptr at block 1
mm_loop:
    VMOVDQU (SI), Y2
    VPMINSD Y2, Y0, Y0               // Y0 = lanewise min(Y2, Y0)
    VPMAXSD Y2, Y1, Y1               // Y1 = lanewise max(Y2, Y1)
    ADDQ $32, SI
    DECQ AX
    JNZ  mm_loop

mm_reduce:

    // horizontal min of Y0 -> AX (low 32 bits), max of Y1 -> DX (low 32 bits)
    VEXTRACTI128 $1, Y0, X3
    VPMINSD X3, X0, X0               // fold lanes 4..7 into 0..3
    VPSHUFD $0x4E, X0, X3           // swap 64-bit halves
    VPMINSD X3, X0, X0
    VPSHUFD $0xB1, X0, X3           // swap 32-bit within pairs
    VPMINSD X3, X0, X0              // lane0 = min over all 8 lanes
    MOVQ X0, AX                      // EAX = running min

    VEXTRACTI128 $1, Y1, X3
    VPMAXSD X3, X1, X1
    VPSHUFD $0x4E, X1, X3
    VPMAXSD X3, X1, X1
    VPSHUFD $0xB1, X1, X3
    VPMAXSD X3, X1, X1
    MOVQ X1, DX                      // EDX = running max

    // scalar tail: (n mod 8) residuals at &res[fullBlocks*8]
    MOVQ CX, BX
    ANDQ $7, BX
    JZ   mm_done
    MOVQ R9, R10
    SHLQ $5, R10                     // fullBlocks * 32 bytes
    ADDQ R8, R10                     // tail ptr
mm_tail:
    MOVL (R10), R11                  // r (32-bit)
    CMPL R11, AX
    JGE  mm_tail_max
    MOVL R11, AX                     // r < min -> new min
mm_tail_max:
    CMPL R11, DX
    JLE  mm_tail_next
    MOVL R11, DX                     // r > max -> new max
mm_tail_next:
    ADDQ $4, R10
    DECQ BX
    JNZ  mm_tail

mm_done:
    MOVL AX, minVal+24(FP)
    MOVL DX, maxVal+28(FP)
    VZEROUPPER
    RET
