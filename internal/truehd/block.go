// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

import (
	"fmt"

	"github.com/BeatGlow/audio/codec/truehd/header"
)

const (
	guardFlags uint8 = 1 << iota
	guardHuffOffset
	guardIIR
	guardFIR
	guardQuantiser
	guardOutputShift
	guardMatrix
	guardBlockSize
)

type matrix struct {
	channel     uint8
	bypass      bool
	ditherScale uint8
	weights     [matrixSlots]int32
}

type predictor struct {
	huffOffset int32
	huffType   int
	huffLSBs   uint8
	fir        filter
	iir        filter
}

type filter struct {
	order   int
	q       uint8
	coeff   [8]int32
	history [8]int32
}

func (s *channelLayer) readBlockHeader(r *header.BitReader, frames int) error {
	if s.update(r, guardFlags) {
		s.guards = uint8(r.Read(8))
	}
	if s.update(r, guardBlockSize) {
		s.blockSize = int(r.Read(9))
		if s.blockSize < 8 || s.blockSize > frames {
			return fmt.Errorf("%w: block size %d", header.ErrMalformed, s.blockSize)
		}
	}
	if s.update(r, guardMatrix) {
		if err := s.readMatrices(r); err != nil {
			return err
		}
	}
	if s.update(r, guardOutputShift) {
		for ch := uint8(0); ch <= s.restart.MaxMatrixChannel; ch++ {
			shift := int8(r.Signed(4))
			if shift > int8(s.restart.MaxShift) {
				return fmt.Errorf("%w: matrix output shift %d", header.ErrMalformed, shift)
			}
			s.outputShift[ch] = shift
		}
	}
	if s.update(r, guardQuantiser) {
		for ch := uint8(0); ch <= s.restart.MaxChannel; ch++ {
			s.quantiser[ch] = uint8(r.Read(4))
		}
	}
	for ch := s.restart.MinChannel; ch <= s.restart.MaxChannel; ch++ {
		if r.Read(1) != 0 {
			if err := s.readPredictor(r, &s.channels[ch]); err != nil {
				return err
			}
		}
	}
	if r.Short {
		return fmt.Errorf("%w: truncated block header", header.ErrMalformed)
	}
	return nil
}

func (s *channelLayer) update(r *header.BitReader, field uint8) bool {
	return s.guards&field != 0 && r.Read(1) != 0
}

func (s *channelLayer) readMatrices(r *header.BitReader) error {
	s.matrixCount = int(r.Read(4))
	for i := range s.matrices[:s.matrixCount] {
		channel := uint8(r.Read(4))
		fraction := int(r.Read(4))
		bypass := r.Read(1) != 0
		if channel > s.restart.MaxMatrixChannel || fraction > 14 {
			return fmt.Errorf("%w: invalid inverse matrix", header.ErrMalformed)
		}
		matrix := matrix{
			channel: channel,
			bypass:  bypass,
		}
		for ch := range matrix.weights[:s.matrixInputCount()] {
			if r.Read(1) != 0 {
				matrix.weights[ch] = r.Signed(fraction+2) << (18 - fraction)
			}
		}
		if s.restart.SyncWord == header.RestartSyncB {
			matrix.ditherScale = uint8(r.Read(4))
		}
		s.matrices[i] = matrix
	}
	return nil
}

func (s *channelLayer) matrixInputCount() int {
	channels := int(s.restart.MaxMatrixChannel) + 1
	if s.restart.SyncWord == header.RestartSyncA {
		channels += 2
	}
	return channels
}

func (s *channelLayer) readPredictor(r *header.BitReader, p *predictor) error {
	if s.update(r, guardFIR) {
		if err := p.fir.read(r, false); err != nil {
			return err
		}
	}
	if s.update(r, guardIIR) {
		if err := p.iir.read(r, true); err != nil {
			return err
		}
	}
	if p.fir.order+p.iir.order > 8 ||
		p.fir.order != 0 && p.iir.order != 0 && p.fir.q != p.iir.q {
		return fmt.Errorf("%w: incompatible prediction filters", header.ErrMalformed)
	}
	if s.update(r, guardHuffOffset) {
		p.huffOffset = r.Signed(15)
	}
	p.huffType = int(r.Read(2))
	p.huffLSBs = uint8(r.Read(5))
	return nil
}

func (f *filter) read(r *header.BitReader, iir bool) error {
	f.order = int(r.Read(4))
	if f.order > 8 || iir && f.order > 4 {
		return fmt.Errorf("%w: prediction filter order %d", header.ErrMalformed, f.order)
	}
	if f.order == 0 {
		return nil
	}
	f.q = uint8(r.Read(4))
	width := int(r.Read(5))
	shift := r.Read(3)
	// Integer coefficients (Q=0) occur in FFmpeg's ordinary FBA output.
	if width == 0 || width+int(shift) > 16 {
		return fmt.Errorf(
			"%w: invalid prediction coefficient Q %d, width %d, shift %d",
			header.ErrMalformed,
			f.q,
			width,
			shift,
		)
	}
	for i := range f.coeff[:f.order] {
		coefficient := r.Signed(width) << shift
		if coefficient == -32768 {
			return fmt.Errorf("%w: invalid prediction coefficient", header.ErrMalformed)
		}
		f.coeff[i] = coefficient
	}
	if r.Read(1) == 0 {
		return nil
	}
	if !iir {
		return fmt.Errorf("%w: new FIR history", header.ErrMalformed)
	}
	width, shift = int(r.Read(4)), r.Read(4)
	for i := range f.history[:f.order] {
		sample := r.Signed(width) << shift
		if sample < -sampleLimit || sample >= sampleLimit {
			return fmt.Errorf("%w: IIR history is outside signed 24-bit range", header.ErrMalformed)
		}
		f.history[i] = sample
	}
	return nil
}

func (d *Decoder) decodeBlock(r *header.BitReader, index int, mask uint8, top, start, end int) error {
	layer := &d.layers[index]
	for ch := layer.restart.MinChannel; ch <= layer.restart.MaxChannel; ch++ {
		lsbs := layer.channels[ch].huffLSBs
		if lsbs > 24 || lsbs > layer.restart.MaxLSBs || layer.quantiser[ch] > lsbs {
			return fmt.Errorf("%w: residual width for channel %d", header.ErrMalformed, ch)
		}
	}
	for frame := start; frame < end; frame++ {
		var bypassed [matrixSlots]int32
		for i, matrix := range layer.matrices[:layer.matrixCount] {
			if matrix.bypass {
				bypassed[i] = int32(r.Read(1))
			}
		}
		for ch := layer.restart.MinChannel; ch <= layer.restart.MaxChannel; ch++ {
			sample, err := layer.channels[ch].decode(r, layer.quantiser[ch])
			if err != nil {
				return fmt.Errorf("channel %d: %w", ch, err)
			}
			layer.samples[frame][ch] = sample
		}
		if index == top {
			if err := d.rematrix(frame, mask, top, bypassed); err != nil {
				return err
			}
		}
	}
	if r.Short {
		return fmt.Errorf("%w: truncated residual block", header.ErrMalformed)
	}
	return nil
}

func (p *predictor) decode(r *header.BitReader, quantiser uint8) (int32, error) {
	first := r.Position
	width := int(p.huffLSBs - quantiser)
	var residual int64
	if p.huffType == 0 {
		residual = int64(r.Read(width))
		if width > 0 {
			residual -= 1 << (width - 1)
		}
	} else {
		code, valid := readHuffman(r, p.huffType)
		if !valid {
			return 0, fmt.Errorf("%w: invalid residual Huffman code", header.ErrMalformed)
		}
		offset := width + 2 - p.huffType
		residual = int64(code)<<width + int64(r.Read(width))
		if offset >= 0 {
			residual -= 1 << offset
		}
	}
	residual = (residual + int64(p.huffOffset)) << quantiser
	if r.Short || r.Position-first > 29 || residual < -sampleLimit || residual >= sampleLimit {
		return 0, fmt.Errorf("%w: residual is outside its coded bounds", header.ErrMalformed)
	}

	q := p.fir.q
	if p.fir.order == 0 {
		q = p.iir.q
	}
	predicted := (p.fir.sum() + p.iir.sum()) >> q
	sample := residual + predicted&^((1<<quantiser)-1)
	iir := sample - predicted
	if sample < -sampleLimit || sample >= sampleLimit || iir < -sampleLimit || iir >= sampleLimit {
		return 0, fmt.Errorf("%w: prediction is outside signed 24-bit range", header.ErrMalformed)
	}
	p.fir.push(int32(sample))
	p.iir.push(int32(iir))
	return int32(sample), nil
}

func (f *filter) sum() int64 {
	var sum int64
	for i, c := range f.coeff[:f.order] {
		sum += int64(c) * int64(f.history[i])
	}
	return sum
}

func (f *filter) push(value int32) {
	copy(f.history[1:], f.history[:])
	f.history[0] = value
}

func (d *Decoder) rematrix(frame int, mask uint8, top int, bypassed [matrixSlots]int32) error {
	layer := &d.layers[top]
	var samples [matrixSlots]int32
	for i := 0; i <= top; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		input := &d.layers[i]
		first, end := input.restart.MinChannel, input.restart.MaxChannel+1
		copy(samples[first:end], input.samples[frame][first:end])
	}
	maxChannel := layer.restart.MaxMatrixChannel
	if layer.restart.SyncWord == header.RestartSyncA {
		seedShift := layer.seed >> 7
		samples[maxChannel+1] = int32(int8(layer.seed>>15)) << layer.restart.DitherShift
		samples[maxChannel+2] = int32(int8(seedShift)) << layer.restart.DitherShift
		layer.seed = (seedShift ^ seedShift<<5 ^ layer.seed<<16) & 0x7fffff
	}
	count := layer.matrixInputCount()
	for i, matrix := range layer.matrices[:layer.matrixCount] {
		var sum int64
		for ch, value := range samples[:count] {
			sum += int64(value) * int64(matrix.weights[ch])
		}
		if matrix.ditherScale != 0 {
			ditherIndex := (layer.matrixCount-i)*(2*frame+1) + frame
			sum += int64(layer.dither[ditherIndex&layer.ditherMask]) << (11 + matrix.ditherScale)
		}
		ch := matrix.channel
		value := (sum >> 18) &^ ((1 << layer.quantiser[ch]) - 1)
		value += int64(bypassed[i])
		if value < -sampleLimit || value >= sampleLimit {
			return fmt.Errorf("%w: matrix output is outside signed 24-bit range", header.ErrMalformed)
		}
		samples[ch] = int32(value)
	}
	for ch := uint8(0); ch <= maxChannel; ch++ {
		shift := layer.outputShift[ch]
		value := int64(samples[ch])
		if shift < 0 {
			value >>= -shift
		} else {
			value <<= shift
		}
		if value < -sampleLimit || value >= sampleLimit {
			return fmt.Errorf("%w: shifted output is outside signed 24-bit range", header.ErrMalformed)
		}
		d.output[layer.restart.ChannelAssignment[ch]][frame] = int32(value)
	}
	return nil
}
