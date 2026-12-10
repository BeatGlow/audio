package pcm

import (
	"encoding/binary"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// The tiled path converts a tile of contiguous interleaved samples in one
// bulk kernel and then splits or joins the channels. Both steps stay in the
// first-level cache. The bulk kernels have a vector form on some platforms
// (see kernels_arm64.go and kernels_amd64.go) and the Go form below, which
// gives the same results and handles every tail.

// tileSamples is the size of the scratch tile in samples.
const tileSamples = 4096

// tiled reports, by storage width in bytes, whether the tiled path beats the
// strided one for decoding. A platform file sets it when it provides vector
// kernels. tiledStereo is the same for two channels, which depend on the pair
// split kernel as well, and tiledPack and tiledPackStereo are the same for
// encoding.
var tiled, tiledStereo, tiledPack, tiledPackStereo [5]bool

// useTile reports whether a decoder or encoder with these parameters takes
// the tiled path.
func useTile(kind audio.Kind, width, channels int, pack bool) bool {
	if kind == audio.FloatPCM || width >= len(tiled) {
		return false
	}
	one, two := tiled, tiledStereo
	if pack {
		one, two = tiledPack, tiledPackStereo
	}
	return one[width] && (channels != 2 || two[width])
}

// The bulk kernels. A platform file replaces them with vector forms when the
// processor has the instructions. The Go forms below stay the fallback and
// the reference for the tests. The source of an unpack kernel and the
// destination of a pack kernel hold at least len(samples)*width bytes, and
// the kernels read or write at most four bytes more.
var (
	unpack16LE = goUnpack16LE
	unpack16BE = goUnpack16BE
	unpack24LE = goUnpack24LE
	unpack24BE = goUnpack24BE
	unpack32LE = goUnpack32LE
	unpack32BE = goUnpack32BE

	pack16LE = goPack16LE
	pack16BE = goPack16BE
	pack24LE = goPack24LE
	pack24BE = goPack24BE
	pack32LE = goPack32LE
	pack32BE = goPack32BE

	deinterleave2 = goDeinterleave2
	interleave2   = goInterleave2

	// gather copies every stride-th sample of src into dst, and scatter
	// the reverse. They split and join the channels of more than two.
	gather  = goGather
	scatter = goScatter
)

// unpackTiled splits interleaved frames into planes through a tile.
func (d *decoder) unpackTiled(block audio.Buffer[int32], src []byte) {
	frames, n := len(block[0]), d.channels
	if n == 1 {
		unpackBulk(block[0], src, d.width, d.big)
		return
	}
	tile := tileSamples / n
	for off := 0; off < frames; off += tile {
		m := min(tile, frames-off)
		tmp := d.tmp[:m*n]
		unpackBulk(tmp, src[off*d.frameBytes:], d.width, d.big)
		switch n {
		case 2:
			deinterleave2(block[0][off:off+m], block[1][off:off+m], tmp)
		default:
			for ch, plane := range block {
				gather(plane[off:off+m], tmp[ch:], n)
			}
		}
	}
}

// unpackBulk converts len(dst) contiguous samples of the given width. The
// source may be longer than the samples; the kernels read at most four
// bytes past them.
func unpackBulk(dst []int32, src []byte, width int, big bool) {
	switch {
	case width == 2 && big:
		unpack16BE(dst, src)
	case width == 2:
		unpack16LE(dst, src)
	case width == 3 && big:
		unpack24BE(dst, src)
	case width == 3:
		unpack24LE(dst, src)
	case big:
		unpack32BE(dst, src)
	default:
		unpack32LE(dst, src)
	}
}

// packTiled stores integer planes left-justified, interleaved, through a tile.
func packTiled[T int32 | uint32](e *encoder, dst []byte, src audio.Buffer[T], off, n int) {
	if e.channels == 1 {
		packBulk(dst, asInt32(src[0][off:off+n]), e.width, e.big, e.shift)
		return
	}
	tile := tileSamples / e.channels
	for at := 0; at < n; at += tile {
		m := min(tile, n-at)
		tmp := e.tmp[:m*e.channels]
		switch e.channels {
		case 2:
			interleave2(tmp, asInt32(src[0][off+at:off+at+m]), asInt32(src[1][off+at:off+at+m]))
		default:
			for ch, plane := range src {
				scatter(tmp[ch:], asInt32(plane[off+at:off+at+m]), e.channels)
			}
		}
		packBulk(dst[at*e.frameBytes:], tmp, e.width, e.big, e.shift)
	}
}

// packBulk stores len(src) contiguous samples shifted left. The destination
// may be longer than the samples; the kernels write at most four bytes past
// them.
func packBulk(dst []byte, src []int32, width int, big bool, shift uint) {
	switch {
	case width == 2 && big:
		pack16BE(dst, src, shift)
	case width == 2:
		pack16LE(dst, src, shift)
	case width == 3 && big:
		pack24BE(dst, src, shift)
	case width == 3:
		pack24LE(dst, src, shift)
	case big:
		pack32BE(dst, src, shift)
	default:
		pack32LE(dst, src, shift)
	}
}

// asInt32 views int32 or uint32 samples as int32. Both have the same layout.
func asInt32[T int32 | uint32](s []T) []int32 {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*int32)(unsafe.Pointer(&s[0])), len(s))
}

// The Go kernels.

func goUnpack16LE(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(int16(binary.LittleEndian.Uint16(src[2*i:])))
	}
}

func goUnpack16BE(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(int16(binary.BigEndian.Uint16(src[2*i:])))
	}
}

func goUnpack24LE(dst []int32, src []byte) {
	unpack24LEStrided(dst, src, 3)
}

func goUnpack24BE(dst []int32, src []byte) {
	unpack24BEStrided(dst, src, 3)
}

func goUnpack32LE(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(binary.LittleEndian.Uint32(src[4*i:]))
	}
}

func goUnpack32BE(dst []int32, src []byte) {
	for i := range dst {
		dst[i] = int32(binary.BigEndian.Uint32(src[4*i:]))
	}
}

func goPack16LE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		binary.LittleEndian.PutUint16(dst[2*i:], uint16(uint32(v)<<shift))
	}
}

func goPack16BE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		binary.BigEndian.PutUint16(dst[2*i:], uint16(uint32(v)<<shift))
	}
}

func goPack24LE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		u := uint32(v) << shift
		b := dst[3*i : 3*i+3 : 3*i+3]
		b[0], b[1], b[2] = byte(u), byte(u>>8), byte(u>>16)
	}
}

func goPack24BE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		u := uint32(v) << shift
		b := dst[3*i : 3*i+3 : 3*i+3]
		b[0], b[1], b[2] = byte(u>>16), byte(u>>8), byte(u)
	}
}

func goPack32LE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		binary.LittleEndian.PutUint32(dst[4*i:], uint32(v)<<shift)
	}
}

func goPack32BE(dst []byte, src []int32, shift uint) {
	for i, v := range src {
		binary.BigEndian.PutUint32(dst[4*i:], uint32(v)<<shift)
	}
}

// goDeinterleave2 splits pairs. len(src) is twice len(left).
func goDeinterleave2(left, right, src []int32) {
	right = right[:len(left)]
	src = src[:2*len(left)]
	for i := range left {
		left[i], right[i] = src[2*i], src[2*i+1]
	}
}

// goInterleave2 joins two planes. len(dst) is twice len(left).
func goInterleave2(dst, left, right []int32) {
	right = right[:len(left)]
	dst = dst[:2*len(left)]
	for i := range left {
		dst[2*i], dst[2*i+1] = left[i], right[i]
	}
}

// goGather sets dst[i] to src[i*stride].
func goGather(dst, src []int32, stride int) {
	for i := range dst {
		dst[i] = src[i*stride]
	}
}

// goScatter sets dst[i*stride] to src[i].
func goScatter(dst, src []int32, stride int) {
	for i, v := range src {
		dst[i*stride] = v
	}
}
