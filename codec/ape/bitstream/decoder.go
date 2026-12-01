// Package bitstream decodes and inspects Monkey's Audio files.
package bitstream

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"slices"
	"sort"

	"github.com/BeatGlow/audio"
)

const (
	apeLeftSilence  = 1
	apeRightSilence = 2
	apePseudoStereo = 4
)

var errAPEFrame = errors.New("invalid Monkey's Audio frame")

func apeReadAt(file io.ReaderAt, dst []byte, offset int64) error {
	_, err := file.ReadAt(dst, offset)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Identifier identifies Monkey's Audio.
const Identifier = "APE"

// Decoder pulls PCM from a seekable APE input.
type Decoder struct {
	ctx        context.Context
	input      *io.SectionReader
	header     apeHeader
	format     audio.Format
	frame      int64
	skip       int
	data       []byte
	block      audio.Buffer[int32]
	view       audio.Buffer[int32]
	floatBlock audio.Buffer[float32]
	floatView  audio.Buffer[float32]
	wraps      []int64
}

// Open prepares decoding from a bounded source positioned at the APE header.
func Open(ctx context.Context, input *io.SectionReader) (*Decoder, error) {
	header, err := readAPEHeader(input, input.Size())
	if err != nil {
		return nil, err
	}
	wraps, err := readAPESeekWraps(input, header)
	if err != nil {
		return nil, err
	}
	kind := audio.SignedPCM
	if header.flags&apeFloatPCM != 0 {
		kind = audio.FloatPCM
	}
	return &Decoder{
		ctx:    ctx,
		input:  input,
		header: header,
		wraps:  wraps,
		format: audio.Format{
			RateHz:   header.rate,
			Layout:   header.layout(ctx, input),
			Encoding: audio.Encoding{Kind: kind, Bits: header.depth},
		},
	}, nil
}

func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }
func (d *Decoder) Close() error            { return nil }

func (d *Decoder) FrameCount() (int64, bool) {
	h := d.header
	return (h.frames-1)*h.frameBlocks + h.finalBlocks, true
}

func (d *Decoder) SeekFrame(frame int64) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	count, _ := d.FrameCount()
	if frame < 0 || frame > count {
		return errors.New("frame seek outside Monkey's Audio source")
	}
	if frame == count {
		d.frame, d.skip = d.header.frames, 0
	} else {
		d.frame = frame / d.header.frameBlocks
		d.skip = int(frame % d.header.frameBlocks)
	}
	return nil
}

func (d *Decoder) NextBlock() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.frame == d.header.frames {
		return nil, io.EOF
	}
	if err := d.decodeFrame(); err != nil {
		return nil, fmt.Errorf("frame %d: %w", d.frame, err)
	}

	d.frame++
	skip := d.skip
	d.skip = 0
	if d.format.Encoding.Kind == audio.FloatPCM {
		d.floatBlock = resizePlanes(d.floatBlock, len(d.block), d.block.Frames())
		for ch, plane := range d.block {
			for i, value := range plane {
				d.floatBlock[ch][i] = apeFloat(value)
			}
		}
		return apeBlockView(d.floatBlock, &d.floatView, skip), nil
	}
	return apeBlockView(d.block, &d.view, skip), nil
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

func readAPESeekWraps(file io.ReaderAt, h apeHeader) ([]int64, error) {
	var raw [4096]byte
	if err := apeReadAt(file, raw[:4], h.seekTable); err != nil {
		return nil, err
	}
	prev := binary.LittleEndian.Uint32(raw[:])
	if prev != uint32(h.audioStart) {
		return nil, errors.New("invalid first Monkey's Audio seek entry")
	}
	if h.audioEnd <= 1<<32 {
		return nil, nil
	}

	// Large APE files retain 32-bit seek entries. Count each rollover
	// once, then use the wrap positions for both reading and random seeks.
	var wraps []int64
	high := h.audioStart &^ (1<<32 - 1)
	for frame := int64(1); frame < h.frames; {
		count := min(h.frames-frame, int64(len(raw)/4))
		if err := apeReadAt(file, raw[:count*4], h.seekTable+4*frame); err != nil {
			return nil, err
		}
		for i := range count {
			low := binary.LittleEndian.Uint32(raw[i*4:])
			if low < prev {
				if h.audioEnd-high < 1<<32 {
					return nil, errAPEFrame
				}
				high += 1 << 32
				wraps = append(wraps, frame+i)
			}
			if int64(low) >= h.audioEnd-high {
				return nil, errAPEFrame
			}
			prev = low
		}
		frame += count
	}
	return wraps, nil
}

func (d *Decoder) seekOffset(frame int64, low uint32) int64 {
	wraps := sort.Search(len(d.wraps), func(i int) bool { return d.wraps[i] > frame })
	return (d.header.audioStart &^ (1<<32 - 1)) + int64(wraps)<<32 + int64(low)
}

func (d *Decoder) frameInput() (apeBytes, int, int, error) {
	h := d.header
	end, blocks := h.audioEnd, h.finalBlocks
	var entries [8]byte
	count := 4
	if d.frame+1 < h.frames {
		count = 8
		blocks = h.frameBlocks
	}
	if err := apeReadAt(d.input, entries[:count], h.seekTable+4*d.frame); err != nil {
		return apeBytes{}, 0, 0, err
	}
	start := d.seekOffset(d.frame, binary.LittleEndian.Uint32(entries[:]))
	if count == 8 {
		end = d.seekOffset(d.frame+1, binary.LittleEndian.Uint32(entries[4:]))
	}
	var seekBit byte
	if h.seekBits != 0 {
		var bits [2]byte
		entries := count / 4
		if err := apeReadAt(d.input, bits[:entries], h.seekBits+d.frame); err != nil {
			return apeBytes{}, 0, 0, err
		}
		if bits[0] >= 32 || bits[1] >= 32 {
			return apeBytes{}, 0, 0, errAPEFrame
		}
		seekBit = bits[0]
		// The next frame may start partway through the final word.
		end += int64((bits[1] + 7) / 8)
	}
	if start < h.audioStart || end > h.audioEnd || end-start < h.minimumFrameBytes() {
		return apeBytes{}, 0, 0, errors.New("invalid Monkey's Audio frame extent")
	}

	// The words are aligned once for the whole audio region.
	startByte := int((start - h.audioStart) & 3)
	alignedStart := start - int64(startByte)
	length := end - alignedStart
	pos := startByte + int(seekBit)/8
	archive := h.version < apePredictorVersion
	if archive {
		// Rice coding can expand a frame well beyond its uncompressed
		// size. Read bounded windows on demand.
		if length > math.MaxInt-7 {
			return apeBytes{}, 0, 0, errors.New("invalid Monkey's Audio frame size")
		}
		padded := (length + 3) &^ 3
		if h.version >= apeArchiveRangeVersion {
			// Range normalization may look into the next word. An
			// unavailable terminal word is implicitly zero.
			padded += 4
		}
		const window = 32 * 1024
		size := int(min(padded, window))
		d.data = slices.Grow(d.data[:0], size)[:size]
		input := apeBytes{
			data: d.data,
			pos:  pos,
			window: apeByteWindow{
				source:  d.input,
				base:    alignedStart,
				end:     min(padded, h.audioEnd-alignedStart),
				padded:  int(padded),
				current: -window,
			},
		}
		return input, int(blocks), int(seekBit) % 8, nil
	}

	if end-start > 16*int64(h.channels)*blocks+16 {
		return apeBytes{}, 0, 0, errors.New("invalid Monkey's Audio frame extent")
	}
	size := int((length + 3) &^ 3)
	d.data = slices.Grow(d.data[:0], size)[:size]
	readSize := min(int64(size), h.audioEnd-alignedStart)
	if err := apeReadAt(d.input, d.data[:readSize], alignedStart); err != nil {
		return apeBytes{}, 0, 0, err
	}
	clear(d.data[readSize:])
	return apeBytes{data: d.data, pos: pos}, int(blocks), 0, nil
}

func (d *Decoder) decodeFrame() error {
	input, blocks, bitOffset, err := d.frameInput()
	if err != nil {
		return err
	}
	archive := d.header.version < apePredictorVersion
	readWord := input.word
	if archive {
		readWord = func() uint32 { return readAPEArchiveBits(&input, &bitOffset, 32) }
	}
	usesSampleSum := d.header.usesArchiveSampleSum()
	var checksum, flags uint32
	if usesSampleSum {
		// The range-coded versions have no sample sum reader. A missing
		// CRC flag selects implicit silence in the vendor decoder.
		if d.header.version < apeArchiveRangeVersion {
			quotient := apeArchiveUnary(&input, &bitOffset)
			value, err := apeArchiveRiceValue(&input, &bitOffset, quotient, 30)
			if err != nil {
				return err
			}
			checksum = uint32(value)
		}
	} else {
		checksum = readWord()
		if d.header.version > apeLastFullCRCVersion && checksum>>31 != 0 {
			checksum &^= 1 << 31
			flags = readWord()
			if flags&^(apeLeftSilence|apeRightSilence|apePseudoStereo) != 0 {
				return errAPEFrame
			}
		}
	}
	channels := d.header.channels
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
	if d.header.depth == 8 && d.header.version <= apeLastUnsignedVersion {
		// Early 8-bit streams predict unsigned WAVE samples.
		for _, plane := range d.block {
			for i := range plane {
				plane[i] -= 128
			}
		}
	}
	return d.verifyFrame(checksum)
}

func (d *Decoder) reconstructArchive(input *apeBytes, bitOffset int, pseudoStereo bool) error {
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

func (d *Decoder) reconstruct(input *apeBytes, pseudoStereo bool) error {
	coder := startAPERange(input)
	h := d.header
	channels := h.channels
	if pseudoStereo {
		channels = 1
	}
	var predictors [apeMaxChannels]apePredictor
	var states [apeMaxChannels]apeEntropy
	for ch := range channels {
		predictors[ch] = newAPEPredictor(h.level, h.version)
		states[ch] = apeEntropy{average: 16384, bits: 10}
	}
	wide := h.depth == 32
	next := func(ch int, cross int64) int64 {
		residual := coder.residual(&states[ch], h.version, wide)
		return predictors[ch].decode(residual, cross, wide)
	}

	var mid int64
	pairs := apeChannelPairs(channels, h.depth)
	for i := range d.block[0] {
		if i%1024 == 0 {
			if err := d.ctx.Err(); err != nil {
				return err
			}
		}
		switch channels {
		case 1:
			d.block[0][i] = int32(next(0, 0))
			if pseudoStereo && h.channels == 2 {
				d.block[1][i] = d.block[0][i]
			}
		case 2:
			var side int64
			if h.version < 3950 {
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

func (d *Decoder) verifyFrame(checksum uint32) error {
	width := d.header.depth / 8
	limit := int64(1) << (d.header.depth - 1)
	var raw [4096]byte
	var crc, sum uint32
	usesSampleSum := d.header.usesArchiveSampleSum()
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
				if width == 1 && d.header.version <= apeLastUnsignedVersion {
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
		if pos > len(raw)-d.header.channels*width {
			crc = crc32.Update(crc, crc32.IEEETable, raw[:pos])
			pos = 0
		}
	}
	if usesSampleSum {
		crc = sum
	} else {
		crc = crc32.Update(crc, crc32.IEEETable, raw[:pos])
		if d.header.version > apeLastFullCRCVersion {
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
