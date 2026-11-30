//go:build (amd64 || arm64) && !purego

package mp3

// Each vector holds two rows of the same parity. The lanes share an input
// load while accumulating in the original sample order.
var mpeg1PolyphasePacked = func() [2][8][16][2]float64 {
	var packed [2][8][16][2]float64
	for parity := range packed {
		for pair := range packed[parity] {
			for k := range packed[parity][pair] {
				row := 4*pair + parity
				packed[parity][pair][k] = [2]float64{
					mpeg1PolyphaseDCT[row][k], mpeg1PolyphaseDCT[row+2][k],
				}
			}
		}
	}
	return packed
}()

func mpeg1PolyphaseTransform(dct *[32]float64, folded *[2][16]float64) {
	mpeg1PolyphaseSIMD(dct, folded, &mpeg1PolyphasePacked)
}

//go:noescape
func mpeg1PolyphaseSIMD(dct *[32]float64, folded *[2][16]float64, packed *[2][8][16][2]float64)
