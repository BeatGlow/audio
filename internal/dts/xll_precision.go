package dts

import (
	"fmt"
	"slices"
)

const maxMappedAssetChannels = 8

// XLLChannelSetPrecision describes the original PCM precision and storage
// width declared by one XLL channel-set header.
type XLLChannelSetPrecision struct {
	Channels    int
	PCMBits     int
	StorageBits int
}

// XLLPrecision reports the ExSS asset's declared maximum PCM resolution and
// the XLL channel-set resolutions in bitstream order. On an error, Sets may
// contain fewer entries than ChannelSetCount.
type XLLPrecision struct {
	AssetBits       int
	ChannelSetCount int
	Sets            []XLLChannelSetPrecision
}

// XLLPrecision returns the bit depths declared by an inspected XLL frame.
// The return value is empty for a Core-only frame.
func (f Frame) XLLPrecision() XLLPrecision { return f.lossless.precision.describe() }

// XLLPrecisionError adds numeric XLL header diagnostics to a parsing or
// decoder profile error. Unwrap preserves the original error classification.
type XLLPrecisionError struct {
	Precision XLLPrecision
	cause     error
}

func (e *XLLPrecisionError) Error() string {
	return fmt.Sprintf("%v (asset PCM bits=%d, channel sets=%d, precision=%+v)",
		e.cause, e.Precision.AssetBits, e.Precision.ChannelSetCount, e.Precision.Sets)
}

func (e *XLLPrecisionError) Unwrap() error { return e.cause }

type xllPrecision struct {
	assetBits int
	setCount  int
	parsed    int
	sets      [maxMappedAssetChannels]XLLChannelSetPrecision
}

func (p *xllPrecision) describe() XLLPrecision {
	return XLLPrecision{
		AssetBits:       p.assetBits,
		ChannelSetCount: p.setCount,
		Sets:            slices.Clone(p.sets[:p.parsed]),
	}
}

func (p *xllPrecision) wrap(err error) error {
	if p.parsed == 0 {
		return err
	}
	return &XLLPrecisionError{
		Precision: p.describe(),
		cause:     err,
	}
}
