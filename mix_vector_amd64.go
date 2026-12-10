//go:build !purego

package audio

import "golang.org/x/sys/cpu"

var haveMixVector = cpu.X86.HasAVX

// mixF32Vector writes n samples, a multiple of eight, to dst. Each sample is
// the sum over terms of the float32 sample at data[channel*stride+i] times
// gain, with every product rounded to float64 and added in term order from
// zero. It is implemented in mix_vector_amd64.s.
//
//go:noescape
func mixF32Vector(dst *float32, n int, data *float32, stride int, terms *channelTerm, count int)

// mixI32Vector is mixF32Vector for int32 samples with a zero center. It
// clamps each sum to [lower, upper] and rounds half away from zero.
//
//go:noescape
func mixI32Vector(dst *int32, n int, data *int32, stride int, terms *channelTerm, count int, lower, upper float64)
