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
