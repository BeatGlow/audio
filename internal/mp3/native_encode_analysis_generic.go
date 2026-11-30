//go:build purego || (!amd64 && !arm64)

package mp3

var mpeg1AnalysisMatrix = func() [mpeg1EncodeSubbands][mpeg1AnalysisPhases]float64 {
	var matrix [mpeg1EncodeSubbands][mpeg1AnalysisPhases]float64
	for band := range matrix {
		for phase := range matrix[band] {
			matrix[band][phase] = mpeg1AnalysisWeight(band, phase)
		}
	}
	return matrix
}()

func mpeg1AnalysisBands(bands *[mpeg1EncodeSubbands]float64, folded *[mpeg1AnalysisPhases]float64) {
	for band, row := range &mpeg1AnalysisMatrix {
		var sum float64
		for i, value := range folded {
			sum += row[i] * value
		}
		bands[band] = sum
	}
}
