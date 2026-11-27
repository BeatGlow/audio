package dts

import (
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func residualCoreFrame(f *Frame) (Frame, error) {
	core, _, err := parseCore(f.Core)
	if err != nil {
		return Frame{}, err
	}
	if core.Fmt.RateHz != f.Fmt.RateHz || core.Samples != f.Samples {
		return Frame{}, fmt.Errorf("%w: XLL and Core rate or frame length differ", ErrUnsupported)
	}
	return core, nil
}

// Advance Core synthesis through independently coded XLL packets too.
// A later residual packet can use their filter and predictor history.
func (d *Decoder) addResidualCore(f *Frame, states []xllSetDecoder, speakers *[32][]int32, next *fixedCoreDecoder) (present, leadIn bool, err error) {
	if len(f.Core) == 0 {
		return false, false, nil
	}
	block, continued, err := d.decodeCompatibleCore(f, next)
	if err != nil {
		if !f.CoreDependent {
			return false, false, nil
		}
		return false, false, err
	}
	if !f.CoreDependent {
		return true, false, nil
	}
	// An applied hierarchy uses Core PCM while its history is established.
	// A single set can combine its first residual with the initial Core PCM.
	leadIn = !continued && f.lossless.downmix.targetCount != 0
	if err := combineCoreResidual(f, states, speakers, next.format.Layout, block.Int32, leadIn); err != nil {
		return false, false, err
	}
	return true, leadIn, nil
}

func (d *Decoder) decodeCompatibleCore(f *Frame, next *fixedCoreDecoder) (codecpcm.Block, bool, error) {
	core, err := residualCoreFrame(f)
	if err != nil {
		return codecpcm.Block{}, false, err
	}
	continued := d.xllCore != nil && d.xllCore.format.RateHz == core.Fmt.RateHz &&
		slices.Equal(d.xllCore.format.Layout, core.Fmt.Layout)
	if continued {
		*next = *d.xllCore
	}
	block, err := next.decode(core)
	return block, continued, err
}

func combineCoreResidual(f *Frame, states []xllSetDecoder, speakers *[32][]int32, coreLayout pcmformat.ChannelLayout, corePCM [][]int32, leadIn bool) error {
	for i, set := range f.lossless.sets[:len(states)] {
		mask := set.mask
		promote := f.Fmt.Encoding.Bits - set.pcmBits
		corePadding := 24 - set.pcmBits
		for channel := range set.channels {
			speaker := bits.TrailingZeros32(mask)
			mask &= mask - 1
			dependent := set.residual&(1<<channel) != 0
			if !dependent && !leadIn {
				continue
			}
			index := coreSpeakerIndex(coreLayout, speaker)
			if index < 0 {
				if dependent {
					return fmt.Errorf("%w: missing Core speaker for XLL residual", ErrUnsupported)
				}
				clear(speakers[speaker])
				continue
			}
			output := speakers[speaker]
			if leadIn {
				// The initial filter history has no preceding access unit.
				// Use the available Core PCM at the channel-set precision.
				limit := int64(1) << (set.pcmBits - 1)
				for n, base := range corePCM[index] {
					v := roundCoreShift(int64(base), corePadding)
					output[n] = int32(max(-limit, min(limit-1, v))) << promote
				}
				continue
			}
			gain := int64(f.lossless.downmix.coreGain[speaker])
			if gain == 0 {
				gain = 1 << 16
			}
			scalable := states[i].band.scalable[channel].shift
			for n, base := range corePCM[index] {
				scaled := roundCoreShift(int64(base)*gain, 16)
				// Residual MSBs are coded relative to Core on the same
				// quantization grid. Add the assembled XLL residual next.
				msb := clipCoreSample(roundCoreShift(scaled, corePadding+scalable))
				value := int64(output[n]) + (int64(msb) << (promote + scalable))
				if value < math.MinInt32 || value > math.MaxInt32 {
					return fmt.Errorf("%w: XLL Core plus residual overflow", ErrInvalid)
				}
				output[n] = int32(value)
			}
		}
	}
	return nil
}

func coreSpeakerIndex(layout pcmformat.ChannelLayout, speaker int) int {
	if speaker == 0 && len(layout) == 1 && layout[0] == pcmformat.Mono {
		return 0
	}
	for _, desc := range speakerPositions {
		if desc.mask&(1<<speaker) != 0 {
			return slices.Index(layout, desc.label)
		}
	}
	return -1
}

func roundCoreShift(v int64, shift int) int64 {
	if shift == 0 {
		return v
	}
	return (v + (1 << (shift - 1))) >> shift
}
