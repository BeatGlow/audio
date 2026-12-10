//go:build arm64 && !purego

package pcm

import "github.com/BeatGlow/audio/internal/cpu"

// The NEON kernels take whole blocks of 16 samples. The wrappers in
// kernels_simd.go run them over whole blocks and finish the tail in Go.

//go:noescape
func unpack16LENEON(dst *int32, src *byte, n int)

//go:noescape
func unpack16BENEON(dst *int32, src *byte, n int)

//go:noescape
func unpack24LENEON(dst *int32, src *byte, n int)

//go:noescape
func unpack24BENEON(dst *int32, src *byte, n int)

//go:noescape
func unpack32BENEON(dst *int32, src *byte, n int)

//go:noescape
func pack16LENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack16BENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack24LENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack24BENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack32LENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func pack32BENEON(dst *byte, src *int32, n int, shift uint)

//go:noescape
func deinterleave2NEON(left, right, src *int32, n int)

//go:noescape
func interleave2NEON(dst, left, right *int32, n int)

//go:noescape
func gather32ARM64(dst, src *int32, stride, n int)

//go:noescape
func scatter32ARM64(dst, src *int32, stride, n int)

func init() {
	if !cpu.HasNEON() {
		return
	}
	unpack16LE = unpackKernel(unpack16LENEON, 2, 0, goUnpack16LE)
	unpack16BE = unpackKernel(unpack16BENEON, 2, 0, goUnpack16BE)
	unpack24LE = unpackKernel(unpack24LENEON, 3, 0, goUnpack24LE)
	unpack24BE = unpackKernel(unpack24BENEON, 3, 0, goUnpack24BE)
	unpack32LE = unpack32LECopy
	unpack32BE = unpackKernel(unpack32BENEON, 4, 0, goUnpack32BE)
	pack16LE = packKernel(pack16LENEON, 2, 0, goPack16LE)
	pack16BE = packKernel(pack16BENEON, 2, 0, goPack16BE)
	pack24LE = packKernel(pack24LENEON, 3, 0, goPack24LE)
	pack24BE = packKernel(pack24BENEON, 3, 0, goPack24BE)
	pack32LE = packKernel(pack32LENEON, 4, 0, goPack32LE)
	pack32BE = packKernel(pack32BENEON, 4, 0, goPack32BE)
	deinterleave2 = splitKernel(deinterleave2NEON)
	interleave2 = joinKernel(interleave2NEON)
	gather = gatherKernel(gather32ARM64)
	scatter = scatterKernel(scatter32ARM64)
	for _, width := range []int{2, 3, 4} {
		tiled[width], tiledStereo[width] = true, true
		tiledPack[width], tiledPackStereo[width] = true, true
	}
}
