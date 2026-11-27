package dts

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Table 7-7 permits a peak-rate smoothing buffer up to 240 KiB.
const maxXLLPending = 240 << 10

func (f *Frame) parseXLL(data []byte, headersOnly bool) (Frame, error) {
	lossless, err := parseLossless(data, f.asset, headersOnly)
	if err != nil {
		return Frame{}, err
	}
	if lossless.CoreDependent && len(f.Core) == 0 {
		return Frame{}, fmt.Errorf("%w: XLL residual without Core audio", ErrInvalid)
	}
	if lossless.Samples != f.asset.samples {
		return Frame{}, fmt.Errorf("%w: ExSS and XLL durations disagree", ErrInvalid)
	}
	lossless.Core = f.Core
	return lossless, nil
}

func validateXLLPending(data []byte) error {
	if len(data) > maxXLLPending {
		return fmt.Errorf("%w: DTS XLL smoothing buffer exceeds 240 KiB", ErrInvalid)
	}
	sync := [...]byte{0x41, 0xa2, 0x95, 0x47}
	if len(data) != 0 && !zeroPadding(data) {
		n := min(len(data), len(sync))
		if !bytes.Equal(data[:n], sync[:n]) {
			return fmt.Errorf("%w: unexpected data after XLL frame", ErrInvalid)
		}
	}
	return nil
}

// Consume one XLL frame per ExSS time interval. Bytes written beyond that
// frame are the front of the following frame and are retained until Decode
// succeeds. The input packet can therefore be reused by the demuxer.
func (d *Decoder) decodeXLLPacket(unit Frame) (codecpcm.Block, error) {
	data := unit.XLL
	syncAt := unit.asset.syncAt
	if syncAt >= 0 && binary.BigEndian.Uint32(data[syncAt:syncAt+4]) != losslessSync {
		return codecpcm.Block{}, fmt.Errorf("%w: missing XLL sync at advertised offset", ErrInvalid)
	}
	switch {
	case !d.xllStarted:
		if syncAt < 0 {
			return codecpcm.Block{}, fmt.Errorf("%w: missing initial XLL sync", ErrInvalid)
		}
		data = data[syncAt:]
	case len(d.xllPending) != 0:
		data = append(d.xllPending, data...)
	case syncAt != 0:
		return codecpcm.Block{}, fmt.Errorf("%w: DTS XLL continuation has no pending frame", ErrInvalid)
	}
	if d.xllDelay != 0 {
		if err := validateXLLPending(data); err != nil {
			return codecpcm.Block{}, err
		}
		block, err := d.decodeXLLDelay(&unit)
		if err != nil {
			return codecpcm.Block{}, err
		}
		d.xllPending = append(d.xllPending[:0], data...)
		d.xllDelay--
		d.xllStarted = true
		return block, nil
	}
	f, err := unit.parseXLL(data, false)
	if err != nil {
		return codecpcm.Block{}, err
	}
	pending := data[len(f.XLL):]
	if err := validateXLLPending(pending); err != nil {
		return codecpcm.Block{}, err
	}
	if !d.format.Equal(f.Fmt) {
		return codecpcm.Block{}, f.lossless.precision.wrap(fmt.Errorf("%w: XLL PCM format changed", ErrUnsupported))
	}
	if err := f.decodeProfile(); err != nil {
		return codecpcm.Block{}, err
	}
	block, err := d.decodeXLL(&f)
	if err != nil {
		return codecpcm.Block{}, err
	}
	if zeroPadding(pending) {
		pending = nil
	}
	d.xllPending = append(d.xllPending[:0], pending...)
	d.xllStarted = true
	return block, nil
}

func (d *Decoder) decodeXLLDelay(unit *Frame) (codecpcm.Block, error) {
	channels := len(d.format.Layout)
	frames := unit.asset.samples
	length := channels * frames
	d.samples = slices.Grow(d.samples[:0], length)[:length]
	clear(d.samples)
	planes := codecpcm.Planes(d.planes[:channels], d.samples, frames, frames)
	if len(unit.Core) == 0 {
		d.xllCore = nil
		return codecpcm.Block{Int32: planes}, nil
	}
	unit.Samples, unit.Fmt = frames, d.format
	var next fixedCoreDecoder
	block, _, err := d.decodeCompatibleCore(unit, &next)
	if err != nil {
		return codecpcm.Block{}, err
	}
	for ch, speaker := range d.format.Layout {
		coreIndex := slices.Index(next.format.Layout, speaker)
		if coreIndex < 0 && speaker == pcmformat.FrontCenter && slices.Equal(next.format.Layout, []pcmformat.Channel{pcmformat.Mono}) {
			coreIndex = 0
		}
		if coreIndex < 0 {
			continue
		}
		shift := 24 - d.format.Encoding.Bits
		for i, sample := range block.Int32[coreIndex] {
			if shift >= 0 {
				limit := int64(1) << (d.format.Encoding.Bits - 1)
				value := roundCoreShift(int64(sample), shift)
				planes[ch][i] = int32(max(-limit, min(limit-1, value)))
			} else {
				planes[ch][i] = sample << -shift
			}
		}
	}
	if d.xllCore == nil {
		d.xllCore = new(fixedCoreDecoder)
	}
	*d.xllCore = next
	return codecpcm.Block{Int32: planes}, nil
}
