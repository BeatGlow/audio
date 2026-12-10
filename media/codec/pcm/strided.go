package pcm

import (
	"encoding/binary"

	"github.com/BeatGlow/audio"
)

// The strided kernels convert one channel at a time. They are the portable
// path and the reference for the vector kernels.

// unpackStrided splits interleaved frames into planes.
func (d *decoder) unpackStrided(block audio.Buffer[int32], src []byte) {
	if d.channels == 2 {
		switch {
		case d.width == 2 && !d.big:
			stereo16LE(block[0], block[1], src)
			return
		case d.width == 2:
			stereo16BE(block[0], block[1], src)
			return
		case d.width == 3 && !d.big:
			stereo24LE(block[0], block[1], src)
			return
		case d.width == 3:
			stereo24BE(block[0], block[1], src)
			return
		}
	}
	stride := d.frameBytes
	for ch, dst := range block {
		in := src[ch*d.width:]
		switch d.width {
		case 1:
			if d.kind == audio.UnsignedPCM {
				for i := range dst {
					dst[i] = int32(in[i*stride])
				}
			} else {
				for i := range dst {
					dst[i] = int32(int8(in[i*stride]))
				}
			}
		case 2:
			if d.big {
				for i := range dst {
					dst[i] = int32(int16(binary.BigEndian.Uint16(in[i*stride:])))
				}
			} else {
				for i := range dst {
					dst[i] = int32(int16(binary.LittleEndian.Uint16(in[i*stride:])))
				}
			}
		case 3:
			if d.big {
				unpack24BEStrided(dst, in, stride)
			} else {
				unpack24LEStrided(dst, in, stride)
			}
		default:
			if d.big {
				for i := range dst {
					dst[i] = int32(binary.BigEndian.Uint32(in[i*stride:]))
				}
			} else {
				for i := range dst {
					dst[i] = int32(binary.LittleEndian.Uint32(in[i*stride:]))
				}
			}
		}
	}
}

// wholeLoads returns how many of n samples at the given stride can be read
// with a four-byte load from in. The last sample of a buffer cannot.
func wholeLoads(n, stride, in int) int {
	if in < 4 {
		return 0
	}
	return min(n, (in-4)/stride+1)
}

func unpack24LEStrided(dst []int32, in []byte, stride int) {
	fast := wholeLoads(len(dst), stride, len(in))
	for i := range dst[:fast] {
		dst[i] = int32(binary.LittleEndian.Uint32(in[i*stride:])<<8) >> 8
	}
	for i := fast; i < len(dst); i++ {
		b := in[i*stride : i*stride+3 : i*stride+3]
		dst[i] = int32(int8(b[2]))<<16 | int32(b[1])<<8 | int32(b[0])
	}
}

func unpack24BEStrided(dst []int32, in []byte, stride int) {
	fast := wholeLoads(len(dst), stride, len(in))
	for i := range dst[:fast] {
		dst[i] = int32(binary.BigEndian.Uint32(in[i*stride:])) >> 8
	}
	for i := fast; i < len(dst); i++ {
		b := in[i*stride : i*stride+3 : i*stride+3]
		dst[i] = int32(int8(b[0]))<<16 | int32(b[1])<<8 | int32(b[2])
	}
}

// The stereo unpackers split interleaved frames in one pass.

func stereo16LE(left, right []int32, src []byte) {
	right = right[:len(left)]
	for i := range left {
		pair := binary.LittleEndian.Uint32(src)
		src = src[4:]
		left[i] = int32(int16(pair))
		right[i] = int32(pair) >> 16
	}
}

func stereo16BE(left, right []int32, src []byte) {
	right = right[:len(left)]
	for i := range left {
		pair := binary.BigEndian.Uint32(src)
		src = src[4:]
		left[i] = int32(pair) >> 16
		right[i] = int32(int16(pair))
	}
}

// The 24-bit stereo unpackers read a frame with one eight-byte load. The last
// frame has only six bytes.

func stereo24LE(left, right []int32, src []byte) {
	right = right[:len(left)]
	last := len(left) - 1
	for i := range left[:max(last, 0)] {
		x := binary.LittleEndian.Uint64(src)
		src = src[6:]
		left[i] = int32(int64(x<<40) >> 40)
		right[i] = int32(int64(x<<16) >> 40)
	}
	if last >= 0 {
		b := src[:6:6]
		left[last] = int32(int8(b[2]))<<16 | int32(b[1])<<8 | int32(b[0])
		right[last] = int32(int8(b[5]))<<16 | int32(b[4])<<8 | int32(b[3])
	}
}

func stereo24BE(left, right []int32, src []byte) {
	right = right[:len(left)]
	last := len(left) - 1
	for i := range left[:max(last, 0)] {
		x := binary.BigEndian.Uint64(src)
		src = src[6:]
		left[i] = int32(int64(x) >> 40)
		right[i] = int32(int64(x<<24) >> 40)
	}
	if last >= 0 {
		b := src[:6:6]
		left[last] = int32(int8(b[0]))<<16 | int32(b[1])<<8 | int32(b[2])
		right[last] = int32(int8(b[3]))<<16 | int32(b[4])<<8 | int32(b[5])
	}
}

// packStrided stores integer planes left-justified, interleaved.
func packStrided[T int32 | uint32](e *encoder, dst []byte, src audio.Buffer[T], off, n int) {
	stride, shift := e.frameBytes, e.shift
	if e.channels == 2 {
		left, right := src[0][off:off+n], src[1][off:off+n]
		switch e.width {
		case 2:
			for i := range left {
				l, r := uint32(left[i])<<shift, uint32(right[i])<<shift
				if e.big {
					binary.BigEndian.PutUint32(dst[4*i:], uint32(uint16(l))<<16|uint32(uint16(r)))
				} else {
					binary.LittleEndian.PutUint32(dst[4*i:], uint32(uint16(l))|uint32(uint16(r))<<16)
				}
			}
			return
		case 3:
			stereo24Pack(dst, left, right, shift, e.big)
			return
		}
	}
	for ch, plane := range src {
		plane = plane[off : off+n]
		out := dst[ch*e.width:]
		switch e.width {
		case 1:
			for i, v := range plane {
				out[i*stride] = byte(uint32(v) << shift)
			}
		case 2:
			if e.big {
				for i, v := range plane {
					binary.BigEndian.PutUint16(out[i*stride:], uint16(uint32(v)<<shift))
				}
			} else {
				for i, v := range plane {
					binary.LittleEndian.PutUint16(out[i*stride:], uint16(uint32(v)<<shift))
				}
			}
		case 3:
			if e.big {
				for i, v := range plane {
					u := uint32(v) << shift
					b := out[i*stride : i*stride+3 : i*stride+3]
					b[0], b[1], b[2] = byte(u>>16), byte(u>>8), byte(u)
				}
			} else {
				for i, v := range plane {
					u := uint32(v) << shift
					b := out[i*stride : i*stride+3 : i*stride+3]
					b[0], b[1], b[2] = byte(u), byte(u>>8), byte(u>>16)
				}
			}
		default:
			if e.big {
				for i, v := range plane {
					binary.BigEndian.PutUint32(out[i*stride:], uint32(v)<<shift)
				}
			} else {
				for i, v := range plane {
					binary.LittleEndian.PutUint32(out[i*stride:], uint32(v)<<shift)
				}
			}
		}
	}
}

// stereo24Pack writes a frame with one eight-byte store. The two spare bytes
// spill into the next frame, which the next store overwrites. The last frame
// copies only its six bytes.
func stereo24Pack[T int32 | uint32](dst []byte, left, right []T, shift uint, big bool) {
	right = right[:len(left)]
	for i := range left {
		l, r := uint64(uint32(left[i])<<shift&0xffffff), uint64(uint32(right[i])<<shift&0xffffff)
		var x uint64
		if big {
			x = l<<40 | r<<16
		} else {
			x = l | r<<24
		}
		if i == len(left)-1 {
			var tail [8]byte
			if big {
				binary.BigEndian.PutUint64(tail[:], x)
			} else {
				binary.LittleEndian.PutUint64(tail[:], x)
			}
			copy(dst[6*i:], tail[:6])
			return
		}
		if big {
			binary.BigEndian.PutUint64(dst[6*i:], x)
		} else {
			binary.LittleEndian.PutUint64(dst[6*i:], x)
		}
	}
}
