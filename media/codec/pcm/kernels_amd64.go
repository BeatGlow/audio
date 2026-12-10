//go:build amd64 && !purego

package pcm

import "github.com/BeatGlow/audio/internal/cpu"

// The SSE kernels take whole blocks of 16 samples. The wrappers in
// kernels_simd.go run them over whole blocks and finish the tail in Go. SSE2
// is part of every amd64 processor. The kernels that shuffle bytes need
// SSSE3.

//go:noescape
func unpack16LESSE2(dst *int32, src *byte, n int)

//go:noescape
func unpack16BESSE2(dst *int32, src *byte, n int)

//go:noescape
func unpack24LESSSE3(dst *int32, src *byte, n int)

//go:noescape
func unpack24BESSSE3(dst *int32, src *byte, n int)

//go:noescape
func unpack32BESSSE3(dst *int32, src *byte, n int)

//go:noescape
func pack16LESSE2(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack16BESSE2(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack24LESSSE3(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack24BESSSE3(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack32LESSE2(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack32BESSSE3(dst *byte, src *int32, n int, shift uint)

//go:noescape
func deinterleave2SSE2(left, right, src *int32, n int)

//go:noescape
func interleave2SSE2(dst, left, right *int32, n int)

//go:noescape
func gather32AMD64(dst, src *int32, stride, n int)

//go:noescape
func scatter32AMD64(dst, src *int32, stride, n int)

func init() {
	// The 24-bit unpack kernels load 16 bytes for 12 bytes of samples and
	// the 24-bit pack kernels store 16, so the last block needs four more
	// bytes after it.
	unpack16LE = unpackKernel(unpack16LESSE2, 2, 0, goUnpack16LE)
	unpack16BE = unpackKernel(unpack16BESSE2, 2, 0, goUnpack16BE)
	unpack32LE = unpack32LECopy
	pack16LE = packKernel(pack16LESSE2, 2, 0, goPack16LE)
	pack16BE = packKernel(pack16BESSE2, 2, 0, goPack16BE)
	pack32LE = packKernel(pack32LESSE2, 4, 0, goPack32LE)
	deinterleave2 = splitKernel(deinterleave2SSE2)
	interleave2 = joinKernel(interleave2SSE2)
	gather = gatherKernel(gather32AMD64)
	scatter = scatterKernel(scatter32AMD64)
	tiled[2], tiledStereo[2], tiledPack[2], tiledPackStereo[2] = true, true, true, true
	tiled[4], tiledStereo[4], tiledPack[4], tiledPackStereo[4] = true, true, true, true
	if cpu.HasSSSE3() {
		unpack24LE = unpackKernel(unpack24LESSSE3, 3, 4, goUnpack24LE)
		unpack24BE = unpackKernel(unpack24BESSSE3, 3, 4, goUnpack24BE)
		unpack32BE = unpackKernel(unpack32BESSSE3, 4, 0, goUnpack32BE)
		pack24LE = packKernel(pack24LESSSE3, 3, 4, goPack24LE)
		pack24BE = packKernel(pack24BESSSE3, 3, 4, goPack24BE)
		pack32BE = packKernel(pack32BESSSE3, 4, 0, goPack32BE)
		tiled[3], tiledStereo[3], tiledPack[3], tiledPackStereo[3] = true, true, true, true
	}
}
