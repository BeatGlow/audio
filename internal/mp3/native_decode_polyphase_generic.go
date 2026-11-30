//go:build purego || (!amd64 && !arm64)

package mp3

func mpeg1PolyphaseTransform(dct *[32]float64, folded *[2][16]float64) {
	for i, row := range &mpeg1PolyphaseDCT {
		bands := &folded[i&1]
		var sum float64
		for k, coefficient := range row {
			sum += bands[k] * coefficient
		}
		dct[i] = sum
	}
}

func mpeg1SynthesisWindowSum(samples *[32]float64, history *[16][64]float64, head int) {
	// Each output accumulates contributions in order from newest to oldest.
	for age := range 16 {
		vector := &history[(head+age)&15]
		half := (*[32]float64)(vector[(age&1)*32:])
		window := (*[32]float64)(mpeg1SynthesisWindow[age*32:])
		for j := range samples {
			samples[j] += half[j] * window[j]
		}
	}
}
