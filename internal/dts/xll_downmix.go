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
	coreGain     [32]int32
	targetCount  int
	sourceCount  int
	shift        uint
}

// configureDownmix prepares the single hierarchical reversal described in
// ETSI TS 102 114 §8.6.2.4. A matrix carried solely as metadata does not
// affect the encoded PCM. Multiple applied matrices require restoration in
// hierarchy order and are outside this profile.
func (plan *losslessPlan) configureDownmix(pcmBits int) error {
	sets := plan.sets[:plan.precision.setCount]
	for i := range sets {
		set := &sets[i]
		// A primary matrix describes a compatibility output. The full
		// channel presentation only reverses non-primary channel sets.
		if set.downmix.primary || !set.downmix.applied {
			continue
		}
		if plan.downmix.targetCount != 0 || !set.hierarchical {
			return fmt.Errorf("%w: XLL applied downmix topology", ErrUnsupported)
		}
		if !plan.scalable && set.pcmBits != pcmBits {
			return fmt.Errorf("%w: XLL applied downmix with padded non-scalable PCM", ErrUnsupported)
		}
		plan.downmix.shift = uint(pcmBits - set.pcmBits)
		if err := plan.downmix.configure(sets[:i], set); err != nil {
			return err
		}
	}
	return nil
}

func (d *xllDownmixPlan) configure(lower []losslessSet, set *losslessSet) error {
	for _, target := range lower {
		if !target.hierarchical {
			continue
		}
		if target.pcmBits != set.pcmBits {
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
		d.coreGain[d.targets[target]] = int32(inverseScale)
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
	// Reverse the matrix at the declared channel-set precision. Rounding the
	// promoted samples would let the matrix change their zero padding bits.
	limit := int64(1) << (pcmBits - int(d.shift) - 1)
	for target, speaker := range d.targets[:d.targetCount] {
		for i := range speakers[speaker] {
			sample := int64(speakers[speaker][i] >> d.shift)
			for source, input := range d.sources[:d.sourceCount] {
				coefficient := d.coefficients[target][source]
				sample -= (int64(speakers[input][i]>>d.shift)*int64(coefficient) + (1 << 14)) >> 15
			}
			if sample < -limit || sample >= limit {
				return fmt.Errorf("%w: XLL inverse downmix exceeds PCM precision", ErrInvalid)
			}
			speakers[speaker][i] = int32(sample) << d.shift
		}
	}
	return nil
}
