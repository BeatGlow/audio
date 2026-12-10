//go:build !purego

package golden_test

import "golang.org/x/sys/cpu"

// The amd64 kernels in dsp use AVX and FMA when the processor has them, which
// changes floating point results. Such machines form their own variant.
func cpuSuffix() string {
	if cpu.X86.HasAVX {
		return "-avx"
	}
	return ""
}
