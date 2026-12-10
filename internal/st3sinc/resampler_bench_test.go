package st3sinc

import "testing"

func BenchmarkResamplerSample(b *testing.B) {
	r := New(49716, 44100)
	var n float32
	next := func() Frame {
		n += 0.001
		if n > 1 {
			n = -1
		}
		return Frame{n, -n}
	}
	var sum float32
	for range b.N {
		f := r.Sample(next)
		sum += f[0] + f[1]
	}
	_ = sum
}
