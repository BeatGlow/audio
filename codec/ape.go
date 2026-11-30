package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
)

const (
	apeMagic           = "MAC "
	apeVersion         = 3990
	apeDescriptorBytes = 52
	apeHeaderBytes     = 24
	apeMaxFrameBlocks  = 1179648

	apeLeftSilence  = 1
	apeRightSilence = 2
	apePseudoStereo = 4
)

var errAPEFrame = errors.New("invalid Monkey's Audio frame")

type apeHeader struct {
	rate        int
	channels    int
	depth       int
	level       int
	frameBlocks int64
	finalBlocks int64
	frames      int64
	seekTable   int64
	audioStart  int64
	audioEnd    int64
}

func readAPEHeader(file io.ReaderAt, size int64) (apeHeader, error) {
	var prefix [6]byte
	if err := apeReadAt(file, prefix[:], 0); err != nil {
		return apeHeader{}, err
	}
	if string(prefix[:4]) != apeMagic {
		return apeHeader{}, audio.ErrUnsupportedFormat
	}
	version := binary.LittleEndian.Uint16(prefix[4:])
	if version != apeVersion {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio version %d.%02d", audio.ErrUnsupportedFormat, version/1000, version%1000/10)
	}

	var descriptor [apeDescriptorBytes]byte
	if err := apeReadAt(file, descriptor[:], 0); err != nil {
		return apeHeader{}, err
	}
	le := binary.LittleEndian
	descriptorBytes := int64(le.Uint32(descriptor[8:]))
	headerBytes := int64(le.Uint32(descriptor[12:]))
	seekBytes := int64(le.Uint32(descriptor[16:]))
	waveHeaderBytes := int64(le.Uint32(descriptor[20:]))
	frameBytes := le.Uint64(descriptor[24:])
	waveTailBytes := int64(le.Uint32(descriptor[32:]))
	if descriptorBytes < apeDescriptorBytes || headerBytes < apeHeaderBytes || seekBytes%4 != 0 {
		return apeHeader{}, errors.New("invalid Monkey's Audio descriptor")
	}

	var header [apeHeaderBytes]byte
	if err := apeReadAt(file, header[:], descriptorBytes); err != nil {
		return apeHeader{}, err
	}
	h := apeHeader{
		rate:        int(le.Uint32(header[20:])),
		channels:    int(le.Uint16(header[18:])),
		depth:       int(le.Uint16(header[16:])),
		level:       int(le.Uint16(header[:])),
		frameBlocks: int64(le.Uint32(header[4:])),
		finalBlocks: int64(le.Uint32(header[8:])),
		frames:      int64(le.Uint32(header[12:])),
		seekTable:   descriptorBytes + headerBytes,
	}
	if h.level < 1000 || h.level > 5000 || h.level%1000 != 0 {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio compression level %d", audio.ErrUnsupportedFormat, h.level)
	}
	h.level = h.level/1000 - 1
	if h.channels != 1 && h.channels != 2 || h.depth != 8 && h.depth != 16 && h.depth != 24 && h.depth != 32 {
		return apeHeader{}, fmt.Errorf("%w: Monkey's Audio %d channels at %d bits", audio.ErrUnsupportedFormat, h.channels, h.depth)
	}
	if h.rate <= 0 || h.frames == 0 || h.frames > seekBytes/4 ||
		h.frameBlocks < 1 || h.frameBlocks > apeMaxFrameBlocks ||
		h.finalBlocks < 1 || h.finalBlocks > h.frameBlocks {
		return apeHeader{}, errors.New("invalid Monkey's Audio frame geometry")
	}

	h.audioStart = h.seekTable + seekBytes + waveHeaderBytes
	if h.audioStart > size || waveTailBytes > size-h.audioStart || frameBytes > uint64(size-h.audioStart-waveTailBytes) {
		return apeHeader{}, io.ErrUnexpectedEOF
	}
	if frameBytes < uint64(h.frames)*6 || frameBytes%4 != 0 {
		return apeHeader{}, errors.New("invalid Monkey's Audio audio data size")
	}
	h.audioEnd = h.audioStart + int64(frameBytes)
	return h, nil
}

func apeReadAt(file io.ReaderAt, dst []byte, offset int64) error {
	_, err := file.ReadAt(dst, offset)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

type apeDecoder struct {
	ctx    context.Context
	input  *io.SectionReader
	header apeHeader
	format audio.Format
	frame  int64
	skip   int
	data   []byte
	block  audio.Buffer[int32]
	view   audio.Buffer[int32]
}

func openAPE(ctx context.Context, input *io.SectionReader) (*apeDecoder, error) {
	header, err := readAPEHeader(input, input.Size())
	if err != nil {
		return nil, err
	}
	var first [4]byte
	if err := apeReadAt(input, first[:], header.seekTable); err != nil {
		return nil, err
	}
	if int64(binary.LittleEndian.Uint32(first[:])) != header.audioStart {
		return nil, errors.New("invalid first Monkey's Audio seek entry")
	}

	layout := audio.MonoLayout
	if header.channels == 2 {
		layout = audio.StereoLayout
	}
	return &apeDecoder{
		ctx:    ctx,
		input:  input,
		header: header,
		format: audio.Format{
			RateHz:   header.rate,
			Layout:   layout,
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: header.depth},
		},
	}, nil
}

func (d *apeDecoder) PCMFormat() audio.Format { return d.format.Clone() }
func (d *apeDecoder) Close() error            { return nil }

func (d *apeDecoder) FrameCount() (int64, bool) {
	h := d.header
	return (h.frames-1)*h.frameBlocks + h.finalBlocks, true
}

func (d *apeDecoder) SeekFrame(frame int64) error {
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

func (d *apeDecoder) NextBlock() (audio.Buffer[int32], error) {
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
	if d.skip == 0 {
		return d.block, nil
	}
	d.view = slices.Grow(d.view[:0], len(d.block))[:len(d.block)]
	for ch, plane := range d.block {
		d.view[ch] = plane[d.skip:]
	}
	d.skip = 0
	return d.view, nil
}

func (d *apeDecoder) frameInput() (apeBytes, int, error) {
	h := d.header
	end, blocks := h.audioEnd, h.finalBlocks
	var entries [8]byte
	count := 4
	if d.frame+1 < h.frames {
		count = 8
		blocks = h.frameBlocks
	}
	if err := apeReadAt(d.input, entries[:count], h.seekTable+4*d.frame); err != nil {
		return apeBytes{}, 0, err
	}
	start := int64(binary.LittleEndian.Uint32(entries[:]))
	if count == 8 {
		end = int64(binary.LittleEndian.Uint32(entries[4:]))
	}
	if start < h.audioStart || end > h.audioEnd ||
		end-start < 6 || end-start > 16*int64(h.channels)*blocks+16 {
		return apeBytes{}, 0, errors.New("invalid Monkey's Audio frame extent")
	}

	// The words are aligned once for the whole audio region.
	startByte := int((start - h.audioStart) & 3)
	alignedStart := start - int64(startByte)
	alignedEnd := h.audioStart + ((end - h.audioStart + 3) &^ 3)
	size := int(alignedEnd - alignedStart)
	d.data = slices.Grow(d.data[:0], size)[:size]
	if err := apeReadAt(d.input, d.data, alignedStart); err != nil {
		return apeBytes{}, 0, err
	}
	return apeBytes{data: d.data, pos: startByte}, int(blocks), nil
}

func (d *apeDecoder) decodeFrame() error {
	input, blocks, err := d.frameInput()
	if err != nil {
		return err
	}
	checksum := input.word()
	var flags uint32
	if checksum>>31 != 0 {
		checksum &^= 1 << 31
		flags = input.word()
		if flags&^(apeLeftSilence|apeRightSilence|apePseudoStereo) != 0 {
			return errAPEFrame
		}
	}
	stereo := d.header.channels == 2
	silent := flags&apeLeftSilence != 0 && (!stereo || flags&apeRightSilence != 0)
	d.block = resizePlanes(d.block, d.header.channels, blocks)
	if silent {
		for _, plane := range d.block {
			clear(plane)
		}
	} else if err := d.reconstruct(&input, stereo && flags&apePseudoStereo == 0); err != nil {
		return err
	}
	if input.err != nil {
		return input.err
	}
	return d.verifyFrame(checksum)
}

func (d *apeDecoder) reconstruct(input *apeBytes, stereo bool) error {
	coder := startAPERange(input)
	x := newAPEPredictor(d.header.level)
	var y apePredictor
	if stereo {
		y = newAPEPredictor(d.header.level)
	}
	const initialAverage = 16384
	avgX, avgY := uint32(initialAverage), uint32(initialAverage)
	var mid int64
	wide := d.header.depth == 32
	for i := range d.block[0] {
		if i%1024 == 0 {
			if err := d.ctx.Err(); err != nil {
				return err
			}
		}
		var side int64
		if stereo {
			side = y.decode(coder.residual(&avgY, wide), mid, wide)
		}
		mid = x.decode(coder.residual(&avgX, wide), side, wide)
		if input.err != nil {
			return input.err
		}
		// The stereo transform uses signed 32-bit samples and rounds
		// the division toward zero, even with the wider predictor.
		left := int32(mid) - int32(side)/2
		d.block[0][i] = left
		if len(d.block) == 2 {
			d.block[1][i] = left + int32(side)
		}
	}
	return nil
}

// The high checksum bit stores the frame-flags marker, so the file
// carries the upper 31 bits of the original PCM CRC.
func (d *apeDecoder) verifyFrame(checksum uint32) error {
	width := d.header.depth / 8
	limit := int64(1) << (d.header.depth - 1)
	var raw [4096]byte
	var crc uint32
	pos := 0
	for i := range d.block[0] {
		for _, plane := range d.block {
			sample := int64(plane[i])
			if sample < -limit || sample >= limit {
				return errAPEFrame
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
	crc = crc32.Update(crc, crc32.IEEETable, raw[:pos])
	if crc>>1 != checksum {
		return fmt.Errorf("%w: PCM checksum mismatch", errAPEFrame)
	}
	return nil
}
