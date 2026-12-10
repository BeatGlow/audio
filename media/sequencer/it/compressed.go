package it

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer/internal/module"
)

// Compressed IT samples have independently coded blocks and separate planes.
func compressedPCM(data []byte, offset, frames int64, planes, width int, signed, doubleDelta bool) (audio.Buffer[float64], error) {
	if _, err := module.Span(data, offset, (frames*int64(planes)+7)/8); err != nil {
		return nil, fmt.Errorf("truncated compressed PCM: %w", err)
	}
	pcm := make(audio.Buffer[float64], planes)
	blockFrames := 32768 / width
	for channel := range pcm {
		pcm[channel] = make([]float64, frames)
		for start := 0; start < int(frames); start += blockFrames {
			header, err := module.Span(data, offset, 2)
			if err != nil {
				return nil, err
			}
			size := int64(module.U16(header))
			block, err := module.Span(data, offset+2, size)
			if err != nil {
				return nil, err
			}
			end := min(start+blockFrames, len(pcm[channel]))
			if err := decodeBlock(block, pcm[channel][start:end], width*8, signed, doubleDelta); err != nil {
				return nil, fmt.Errorf("compressed channel %d at source frame %d: %w", channel, start, err)
			}
			offset += 2 + size
		}
	}
	return pcm, nil
}

type bitReader struct {
	data      []byte
	value     uint32
	available int
}

func (r *bitReader) read(width int) (int, bool) {
	for r.available < width {
		if len(r.data) == 0 {
			return 0, false
		}
		r.value |= uint32(r.data[0]) << r.available
		r.available += 8
		r.data = r.data[1:]
	}
	value := int(r.value & (1<<width - 1))
	r.value >>= width
	r.available -= width
	return value, true
}

func decodeBlock(data []byte, dst []float64, bits int, signed, doubleDelta bool) error {
	reader := bitReader{data: data}
	maxWidth := bits + 1
	width := maxWidth
	mask, midpoint := 1<<bits-1, 1<<(bits-1)
	var delta, sum int
	for i := 0; i < len(dst); {
		value, ok := reader.read(width)
		if !ok {
			return errors.New("truncated bit stream")
		}
		next, change, err := compressedWidth(&reader, value, width, bits)
		if err != nil {
			return err
		}
		if change {
			if next < 1 || next > maxWidth {
				return fmt.Errorf("invalid PCM bit width %d", next)
			}
			width = next
			continue
		}
		if width < bits && value&(1<<(width-1)) != 0 {
			value -= 1 << width
		}
		delta = (delta + value) & mask
		value = delta
		if doubleDelta {
			sum = (sum + delta) & mask
			value = sum
		}
		if signed {
			value = (value + midpoint) & mask
		}
		dst[i] = float64(value-midpoint) / float64(midpoint)
		i++
	}
	return nil
}

func compressedWidth(r *bitReader, value, width, bits int) (int, bool, error) {
	maxWidth := bits + 1
	switch {
	case width == maxWidth:
		if value&(1<<bits) != 0 {
			return (value + 1) & 255, true, nil
		}
		return width, false, nil
	case width < 7:
		if value != 1<<(width-1) {
			return width, false, nil
		}
		code, ok := r.read(3 + bits/16)
		if !ok {
			return 0, false, errors.New("truncated PCM width change")
		}
		value = code + 1
	default:
		// The middle-width escape band straddles its signed midpoint.
		border := ((1<<bits)-1)>>(maxWidth-width) - bits/2
		if value <= border || value > border+bits {
			return width, false, nil
		}
		value -= border
	}
	if value >= width {
		value++
	}
	return value, true, nil
}
