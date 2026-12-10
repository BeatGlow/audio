// Package ape decodes Monkey's Audio.
package ape

import (
	"context"
	"fmt"
	"hash/crc32"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

const (
	apeLeftSilence  = 1
	apeRightSilence = 2
	apePseudoStereo = 4
)

var errAPEFrame = media.Corruptf("invalid Monkey's Audio frame")

// FrameDecoder reconstructs PCM from the stored form of one frame. It holds
// no state between frames, because each frame resets the predictors and the
// range coder.
type FrameDecoder struct {
	ctx        context.Context
	header     Header
	block      audio.Buffer[int32]
	view       audio.Buffer[int32]
	floatBlock audio.Buffer[float32]
	floatView  audio.Buffer[float32]
}

// NewFrameDecoder returns a decoder for the stream that h describes. Only
// the format fields of h are used: the version, level, channels, depth and
// the flags.
func NewFrameDecoder(ctx context.Context, h Header) *FrameDecoder {
	return &FrameDecoder{ctx: ctx, header: h}
}

// Decode reconstructs one frame of blocks sample frames. data holds the
// frame as Frames.AppendFrame delivers it, and bit is the position of the
// frame's first bit within data. It returns audio.Buffer[int32], or
// audio.Buffer[float32] for floating-point streams, borrowed until the next
// call.
func (d *FrameDecoder) Decode(data []byte, bit, blocks int) (audio.Block, error) {
	if bit < 0 || bit/8 >= len(data) || d.header.Version >= PredictorVersion && bit%8 != 0 {
		return nil, errAPEFrame
	}
	if blocks < 1 || int64(blocks) > d.header.FrameBlocks {
		return nil, errAPEFrame
	}
	input := apeBytes{data: data, pos: bit / 8}
	bitOffset := 0
	if d.header.Version < PredictorVersion {
		bitOffset = bit % 8
	}
	if err := d.decodeFrame(input, blocks, bitOffset); err != nil {
		return nil, err
	}
	return d.output(0), nil
}

// output returns the decoded frame without its first skip sample frames.
func (d *FrameDecoder) output(skip int) audio.Block {
	if d.header.FloatingPoint() {
		d.floatBlock = resizePlanes(d.floatBlock, len(d.block), d.block.Frames())
		for ch, plane := range d.block {
			for i, value := range plane {
				d.floatBlock[ch][i] = apeFloat(value)
			}
		}
		return apeBlockView(d.floatBlock, &d.floatView, skip)
	}
	return apeBlockView(d.block, &d.view, skip)
}

func apeBlockView[T audio.Sample](block audio.Buffer[T], view *audio.Buffer[T], skip int) audio.Buffer[T] {
	if skip == 0 {
		return block
	}
	*view = slices.Grow((*view)[:0], len(block))[:len(block)]
	for ch, plane := range block {
		(*view)[ch] = plane[skip:]
	}
	return *view
}

// The IEEE exponent is folded before integer prediction. Negative values
// complement the folded word, which places both signs of zero near each
// other. Decode the bits directly, preserving signs and NaN payloads.
func apeFloat(value int32) float32 {
	bits := uint32(value)
	if value < 0 {
		bits = ^bits | 1<<31
	}
	return math.Float32frombits(bits ^ 0x3c000000)
}

func (d *FrameDecoder) decodeFrame(input apeBytes, blocks, bitOffset int) error {
	var err error
	archive := d.header.Version < PredictorVersion
	readWord := input.word
	if archive {
		readWord = func() uint32 { return readAPEArchiveBits(&input, &bitOffset, 32) }
	}
	usesSampleSum := d.header.UsesArchiveSampleSum()
	var checksum, flags uint32
	if usesSampleSum {
		// The range-coded versions have no sample sum reader. A missing
		// CRC flag selects implicit silence in the vendor decoder.
		if d.header.Version < ArchiveRangeVersion {
			quotient := apeArchiveUnary(&input, &bitOffset)
			value, err := apeArchiveRiceValue(&input, &bitOffset, quotient, 30)
			if err != nil {
				return err
			}
			checksum = uint32(value)
		}
	} else {
		checksum = readWord()
		if d.header.Version > LastFullCRCVersion && checksum>>31 != 0 {
			checksum &^= 1 << 31
			flags = readWord()
			if flags&^(apeLeftSilence|apeRightSilence|apePseudoStereo) != 0 {
				return errAPEFrame
			}
		}
	}
	channels := d.header.Channels
	silent := usesSampleSum && checksum == 0 || flags&apeLeftSilence != 0 && (channels == 1 ||
		channels == 2 && flags&apeRightSilence != 0)
	d.block = resizePlanes(d.block, channels, blocks)
	if silent {
		for _, plane := range d.block {
			clear(plane)
		}
	} else {
		pseudoStereo := flags&apePseudoStereo != 0
		if archive {
			err = d.reconstructArchive(&input, bitOffset, pseudoStereo)
		} else {
			err = d.reconstruct(&input, pseudoStereo)
		}
		if err != nil {
			return err
		}
	}
	if input.err != nil {
		return input.err
	}
	if d.header.Depth == 8 && d.header.Version <= LastUnsignedVersion {
		// Early 8-bit streams predict unsigned WAVE samples.
		for _, plane := range d.block {
			for i := range plane {
				plane[i] -= 128
			}
		}
	}
	return d.verifyFrame(checksum)
}

func (d *FrameDecoder) reconstructArchive(input *apeBytes, bitOffset int, pseudoStereo bool) error {
	x := d.block[0]
	var y []int32
	if len(d.block) == 2 && !pseudoStereo {
		y = d.block[1]
	}
	if err := decodeAPEArchiveResiduals(d.ctx, d.header, input, bitOffset, x, y); err != nil {
		return err
	}
	if err := reconstructAPEArchive(d.ctx, d.header, x, y); err != nil {
		return err
	}
	if y != nil {
		for i, mid := range x {
			x[i], y[i] = apeStereo(mid, y[i])
		}
	} else if pseudoStereo && len(d.block) == 2 {
		copy(d.block[1], x)
	}
	return nil
}

func (d *FrameDecoder) reconstruct(input *apeBytes, pseudoStereo bool) error {
	coder := startAPERange(input)
	h := d.header
	channels := h.Channels
	if pseudoStereo {
		channels = 1
	}
	var predictors [MaxChannels]apePredictor
	var states [MaxChannels]apeEntropy
	for ch := range channels {
		predictors[ch] = newAPEPredictor(h.Level, h.Version)
		states[ch] = apeEntropy{average: 16384, bits: 10}
	}
	wide := h.Depth == 32
	next := func(ch int, cross int64) int64 {
		residual := coder.residual(&states[ch], h.Version, wide)
		return predictors[ch].decode(residual, cross, wide)
	}

	var mid int64
	pairs := apeChannelPairs(channels, h.Depth)
	for i := range d.block[0] {
		if i%1024 == 0 {
			if err := d.ctx.Err(); err != nil {
				return err
			}
		}
		switch channels {
		case 1:
			d.block[0][i] = int32(next(0, 0))
			if pseudoStereo && h.Channels == 2 {
				d.block[1][i] = d.block[0][i]
			}
		case 2:
			var side int64
			if h.Version < 3950 {
				mid = next(0, 0)
				side = next(1, 0)
			} else {
				side = next(1, mid)
				mid = next(0, side)
			}
			d.block[0][i], d.block[1][i] = apeStereo(int32(mid), int32(side))
		default:
			for ch := range channels {
				d.block[ch][i] = int32(next(ch, 0))
			}
			for _, ch := range pairs {
				d.block[ch][i], d.block[ch+1][i] = apeStereo(d.block[ch][i], d.block[ch+1][i])
			}
		}
		if input.err != nil {
			return input.err
		}
	}
	return nil
}

// The stereo transform uses signed 32-bit samples, even with a wider
// predictor. Go integer division supplies the required rounding toward zero.
func apeStereo(mid, side int32) (int32, int32) {
	left := mid - side/2
	return left, left + side
}

func apeChannelPairs(channels, depth int) []int {
	if depth != 16 && depth != 24 {
		return nil
	}
	switch {
	case channels == 4:
		return []int{0, 2}
	case channels == 6 || channels == 7:
		return []int{0, 4}
	case channels >= 8:
		return []int{0, 4, 6}
	default:
		return nil
	}
}

func (d *FrameDecoder) verifyFrame(checksum uint32) error {
	width := d.header.Depth / 8
	limit := int64(1) << (d.header.Depth - 1)
	var raw [4096]byte
	var crc, sum uint32
	usesSampleSum := d.header.UsesArchiveSampleSum()
	pos := 0
	for i := range d.block[0] {
		for _, plane := range d.block {
			sample := int64(plane[i])
			if sample < -limit || sample >= limit {
				return errAPEFrame
			}
			if usesSampleSum {
				// Old checksums sum the magnitudes in the predictor's PCM
				// representation, which was originally unsigned at 8 bits.
				if width == 1 && d.header.Version <= LastUnsignedVersion {
					sample += 128
				}
				if sample < 0 {
					sample = -sample
				}
				sum += uint32(sample)
				continue
			}
			if width == 1 {
				sample += 128 // CRC uses the stored unsigned 8-bit PCM.
			}
			for j := range width {
				raw[pos] = byte(sample >> (8 * j))
				pos++
			}
		}
		if pos > len(raw)-d.header.Channels*width {
			crc = crc32.Update(crc, crc32.IEEETable, raw[:pos])
			pos = 0
		}
	}
	if usesSampleSum {
		crc = sum
	} else {
		crc = crc32.Update(crc, crc32.IEEETable, raw[:pos])
		if d.header.Version > LastFullCRCVersion {
			crc >>= 1 // The high stored bit identifies the frame flags.
		}
	}
	if crc != checksum {
		return fmt.Errorf("%w: PCM checksum mismatch", errAPEFrame)
	}
	return nil
}

func resizePlanes[T int32 | float32 | float64](planes [][]T, channels, frames int) [][]T {
	if len(planes) == 0 {
		planes = make([][]T, channels)
	}
	for ch := range planes {
		if cap(planes[ch]) < frames {
			planes[ch] = make([]T, frames)
		} else {
			planes[ch] = planes[ch][:frames]
		}
	}
	return planes
}
