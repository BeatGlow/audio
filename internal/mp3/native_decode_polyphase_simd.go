//go:build (amd64 || arm64) && !purego

package mp3

// Each group uses one input load for eight rows of the same parity.
// Four accumulators keep the original sample order in every row.
var mpeg1PolyphasePacked = func() [2][2][16][4][2]float64 {
	var packed [2][2][16][4][2]float64
	for parity := range packed {
		for group := range packed[parity] {
			for k := range packed[parity][group] {
				for pair := range packed[parity][group][k] {
					row := 16*group + 4*pair + parity
					packed[parity][group][k][pair] = [2]float64{
						mpeg1PolyphaseDCT[row][k], mpeg1PolyphaseDCT[row+2][k],
					}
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
func mpeg1PolyphaseSIMD(dct *[32]float64, folded *[2][16]float64, packed *[2][2][16][4][2]float64)

// mpeg1SynthesisWindowSum sums each output in the original age order.
//
//go:noescape
func mpeg1SynthesisWindowSum(samples *[32]float64, history *[16][64]float64, head int)
