package dts

import "fmt"

const lfeInterpolation = 64

// readCoreLFE reads the signed LFE samples followed by their scale in
// ETSI TS 102 114 Table 5-29.
func readCoreLFE(r *bitReader, dst []float64) error {
	for i := range dst {
		dst[i] = float64(int8(r.read(8)))
	}
	index := int(r.read(8))
	if r.err != nil {
		return r.err
	}
	if index >= len(coreRMS7) {
		return fmt.Errorf("%w: DTS Core LFE scale factor %d", ErrInvalid, index)
	}
	scale := float64(coreRMS7[index]) * (0.035 / (1 << 23))
	for i := range dst {
		dst[i] *= scale
	}
	return nil
}

type coreLFE struct {
	history [len(coreLFEFIR) / lfeInterpolation]float64
	current int
}

// synthesize applies the 64× polyphase interpolation in Annex C.3.7.
func (lfe *coreLFE) synthesize(input []float64, dst []float32) {
	for i, sample := range input {
		lfe.history[lfe.current] = sample
		for phase := range lfeInterpolation {
			var sum float64
			for tap := range lfe.history {
				value := lfe.history[(lfe.current+tap)%len(lfe.history)]
				sum += value * coreLFEFIR[phase+tap*lfeInterpolation]
			}
			dst[i*lfeInterpolation+phase] = float32(sum)
		}
		lfe.current = (lfe.current + len(lfe.history) - 1) % len(lfe.history)
	}
}
