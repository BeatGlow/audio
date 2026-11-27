package dts

import (
	"fmt"
	"math/bits"
)

type xllDownmix struct {
	matrix  bitReader
	applied bool
	primary bool
}

type xllDownmixPlan struct {
	targets      [maxMappedAssetChannels]int
	sources      [maxMappedAssetChannels]int
	coefficients [maxMappedAssetChannels][maxMappedAssetChannels]int32
	targetCount  int
	sourceCount  int
}

// configureDownmix prepares the single hierarchical reversal described in
// ETSI TS 102 114 §8.6.2.4. A matrix carried solely as metadata does not
// affect the encoded PCM. Multiple applied matrices require restoration in
// hierarchy order and are outside this profile.
func (plan *losslessPlan) configureDownmix(pcmBits int) error {
	sets := plan.sets[:plan.precision.setCount]
	for i := range sets {
		set := &sets[i]
		if set.downmix.primary {
			return fmt.Errorf("%w: XLL primary channel-set downmix matrix", ErrUnsupported)
		}
		if !set.downmix.applied {
			continue
		}
		if plan.downmix.targetCount != 0 || !set.hierarchical || set.storage != pcmBits || set.pcmBits != pcmBits {
			return fmt.Errorf("%w: XLL applied downmix topology or precision", ErrUnsupported)
		}
		if err := plan.downmix.configure(sets[:i], set, pcmBits); err != nil {
			return err
		}
	}
	return nil
}

func (d *xllDownmixPlan) configure(lower []losslessSet, set *losslessSet, pcmBits int) error {
	for _, target := range lower {
		if !target.hierarchical {
			continue
		}
		if target.storage != pcmBits || target.pcmBits != pcmBits {
			return fmt.Errorf("%w: XLL applied downmix between differing PCM precisions", ErrUnsupported)
		}
		d.targetCount += appendXLLMatrixSpeakers(d.targets[d.targetCount:], target.mask)
	}
	if d.targetCount == 0 {
		return fmt.Errorf("%w: XLL applied downmix has no lower hierarchical channels", ErrInvalid)
	}
	d.sourceCount = appendXLLMatrixSpeakers(d.sources[:], set.mask)

	// Table 8-4 places a scale and one coefficient per source in each
	// destination column. Speaker order within each set follows its mask.
	r := set.downmix.matrix
	var commonScale uint32
	for target := range d.targetCount {
		code := r.read(9)
		index := int(code&0xff) - 1
		if r.err != nil || index < xllInverseScaleFirst || index >= len(xllDownmixQ15) {
			return fmt.Errorf("%w: invalid XLL downmix scale %#x", ErrInvalid, code)
		}
		if code&0x100 == 0 || (target != 0 && code != commonScale) {
			return fmt.Errorf("%w: XLL applied downmix requires uniform positive scales", ErrUnsupported)
		}
		commonScale = code
		inverseScale := int64(xllInverseScaleQ16[index-xllInverseScaleFirst])
		for source := range d.sourceCount {
			coefficient, err := readXLLDownmixCoefficient(&r)
			if err != nil {
				return err
			}
			// Annex C.9 combines the two quantized factors before
			// subtracting the source's contribution from the target.
			d.coefficients[target][source] = int32((inverseScale*coefficient + (1 << 15)) >> 16)
		}
	}
	return nil
}

func appendXLLMatrixSpeakers(dst []int, mask uint32) int {
	ch := 0
	for mask != 0 {
		dst[ch] = bits.TrailingZeros32(mask)
		mask &= mask - 1
		ch++
	}
	return ch
}

func readXLLDownmixCoefficient(r *bitReader) (int64, error) {
	code := r.read(9)
	index := int(code&0xff) - 1
	if r.err != nil || index >= len(xllDownmixQ15) {
		return 0, fmt.Errorf("%w: invalid XLL downmix coefficient %#x", ErrInvalid, code)
	}
	if index < 0 {
		return 0, nil
	}
	gain := int64(xllDownmixQ15[index])
	if code&0x100 == 0 {
		gain = -gain
	}
	return gain, nil
}

func (d *xllDownmixPlan) restore(speakers *[32][]int32, pcmBits int) error {
	limit := int64(1) << (pcmBits - 1)
	for target, speaker := range d.targets[:d.targetCount] {
		for i := range speakers[speaker] {
			sample := int64(speakers[speaker][i])
			for source, input := range d.sources[:d.sourceCount] {
				coefficient := d.coefficients[target][source]
				sample -= (int64(speakers[input][i])*int64(coefficient) + (1 << 14)) >> 15
			}
			if sample < -limit || sample >= limit {
				return fmt.Errorf("%w: XLL inverse downmix exceeds PCM precision", ErrInvalid)
			}
			speakers[speaker][i] = int32(sample)
		}
	}
	return nil
}
