//go:build (amd64 || arm64) && !purego

package mp3

const mpeg1AnalysisBatch = 8

type mpeg1AnalysisWeights [mpeg1EncodeSubbands / mpeg1AnalysisBatch][mpeg1AnalysisPhases][mpeg1AnalysisBatch]float64

// Each coefficient block holds eight bands for one tap so the bands
// share the input load and still sum their taps in the original order.
var mpeg1AnalysisPacked = func() mpeg1AnalysisWeights {
	var packed mpeg1AnalysisWeights
	for group := range packed {
		for phase := range packed[group] {
			for lane := range packed[group][phase] {
				packed[group][phase][lane] = mpeg1AnalysisWeight(group*mpeg1AnalysisBatch+lane, phase)
			}
		}
	}
	return packed
}()

func mpeg1AnalysisBands(bands *[mpeg1EncodeSubbands]float64, folded *[mpeg1AnalysisPhases]float64) {
	mpeg1AnalysisSIMD(bands, folded, &mpeg1AnalysisPacked)
}

//go:noescape
func mpeg1AnalysisSIMD(bands *[mpeg1EncodeSubbands]float64, folded *[mpeg1AnalysisPhases]float64, weights *mpeg1AnalysisWeights)
