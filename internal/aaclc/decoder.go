// Package aaclc decodes AAC Low Complexity.
package aaclc

import (
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/bits"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

const (
	singleChannel = iota
	channelPair
	couplingChannel
	lfeChannel
	dataStream
	programConfig
	fill
	endBlock
)

var (
	errInvalidWindow   = media.Corruptf("invalid AAC-LC window or scalefactor band")
	errInvalidScale    = media.Corruptf("invalid AAC-LC scalefactor")
	errInvalidCodeword = media.Corruptf("invalid AAC-LC codeword")
	errInvalidElement  = media.Corruptf("AAC-LC elements do not match channel configuration")
)

type audioElement struct {
	id    int
	first int
	width int
	tag   int
}

var channelElements = [...][]audioElement{
	1: {{id: singleChannel, first: 0, width: 1}},
	2: {{id: channelPair, first: 0, width: 2}},
	3: {{id: singleChannel, first: 2, width: 1}, {id: channelPair, first: 0, width: 2}},
	4: {
		{id: singleChannel, first: 2, width: 1}, {id: channelPair, first: 0, width: 2},
		{id: singleChannel, first: 3, width: 1},
	},
	5: {
		{id: singleChannel, first: 2, width: 1}, {id: channelPair, first: 0, width: 2},
		{id: channelPair, first: 3, width: 2},
	},
	6: {
		{id: singleChannel, first: 2, width: 1}, {id: channelPair, first: 0, width: 2},
		{id: channelPair, first: 4, width: 2}, {id: lfeChannel, first: 3, width: 1},
	},
}

var channelLayouts = [...]audio.Layout{
	1: {audio.Mono},
	2: {audio.FrontLeft, audio.FrontRight},
	3: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter},
	4: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackCenter},
	5: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight},
	6: {audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight},
}

// Extension holds a fill element and the PCM channels of the audio
// element it follows. Data starts with the four-bit extension type.
type Extension struct {
	FirstChannel int
	Channels     int
	Data         []byte
}

// Decoder converts raw AAC-LC data blocks to planar float32 PCM.
type Decoder struct {
	format     audio.Format
	rateIndex  int
	elements   []audioElement
	tagged     bool
	bank       filterbank
	random     uint32
	streams    []channelStream
	pcm        [][SamplesPerFrame]float32
	planes     audio.Buffer[float32]
	extensions []Extension
}

// NewDecoder creates a decoder for a standard channel configuration and
// an indexed AAC sampling frequency.
func NewDecoder(rate, channelConfig int) (*Decoder, error) {
	if channelConfig < 1 || channelConfig >= len(channelLayouts) {
		return nil, unsupported("AAC-LC channel configuration %d", channelConfig)
	}
	return newDecoder(rate, channelLayouts[channelConfig], channelElements[channelConfig])
}

// ProgramElement names an SCE or CPE in a mono or stereo program.
type ProgramElement struct {
	Pair bool
	Tag  int
}

// NewProgramDecoder uses explicitly tagged elements in presentation order.
func NewProgramDecoder(rate int, program []ProgramElement) (*Decoder, error) {
	if len(program) == 0 || len(program) > 2 {
		return nil, unsupported("AAC-LC program with %d audio elements", len(program))
	}
	elements := make([]audioElement, len(program))
	channels := 0
	for i, entry := range program {
		if entry.Tag < 0 || entry.Tag > 15 {
			return nil, errInvalidElement
		}
		id, width := singleChannel, 1
		if entry.Pair {
			id, width = channelPair, 2
		}
		elements[i] = audioElement{id: id, first: channels, width: width, tag: entry.Tag}
		channels += width
	}
	if channels > 2 || len(program) == 2 && program[0] == program[1] {
		return nil, unsupported("AAC-LC program layout")
	}
	d, err := newDecoder(rate, channelLayouts[channels], elements)
	if err != nil {
		return nil, err
	}
	d.tagged = true
	return d, nil
}

func newDecoder(rate int, layout audio.Layout, elements []audioElement) (*Decoder, error) {
	index := mpeg4audio.FrequencyIndex(rate)
	if index < 0 {
		return nil, unsupported("AAC-LC rate %d", rate)
	}
	return &Decoder{
		format: audio.Format{
			RateHz:   rate,
			Layout:   layout,
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		},
		rateIndex: index,
		elements:  elements,
		bank: filterbank{
			long:    newMDCT(SamplesPerFrame),
			short:   newMDCT(shortFrame),
			overlap: make([][SamplesPerFrame]float64, len(layout)),
		},
		random:  1,
		streams: make([]channelStream, len(layout)),
		pcm:     make([][SamplesPerFrame]float32, len(layout)),
		planes:  make(audio.Buffer[float32], len(layout)),
	}, nil
}

// ChannelElement identifies the PCM planes carried by one AAC element.
type ChannelElement struct {
	FirstChannel int
	Channels     int
	LFE          bool
}

// ChannelElements reports how the configured bitstream groups its PCM planes.
func (d *Decoder) ChannelElements() []ChannelElement {
	groups := make([]ChannelElement, len(d.elements))
	for i, element := range d.elements {
		groups[i] = ChannelElement{
			FirstChannel: element.first,
			Channels:     element.width,
			LFE:          element.id == lfeChannel,
		}
	}
	return groups
}

// PCMFormat reports the decoded sampling frequency and plane order.
func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

// Extensions returns the fill elements encountered by the last decode.
// The slice and payloads are valid until the next call to Decode or ProbeSBR.
func (d *Decoder) Extensions() []Extension { return d.extensions }

// ProbeSBR checks a packet for an in-band SBR extension without changing
// the synthesis history. A detected extension takes precedence over a later
// syntax error, allowing callers to select the appropriate profile decoder.
func (d *Decoder) ProbeSBR(packet []byte) (bool, error) {
	err := d.parse(packet, false)
	for _, extension := range d.extensions {
		switch extension.Data[0] >> 4 {
		case 13, 14:
			return true, nil
		}
	}
	return false, err
}

// Decode decodes one raw data block. The returned planes are read-only and
// valid until the next call to Decode.
func (d *Decoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if err := d.parse(packet, true); err != nil {
		return nil, err
	}
	for i := range d.planes {
		c := &d.streams[i]
		if c.hasTNS {
			c.applyTNS()
		}
		d.planes[i] = d.pcm[i][:]
		d.bank.synthesize(i, c, d.planes[i])
	}
	return d.planes, nil
}

func (d *Decoder) parse(packet []byte, reconstruct bool) (err error) {
	b := bits.New(packet)
	clear(d.extensions)
	d.extensions = d.extensions[:0]
	if len(packet) > (1<<13)-1 {
		return fmt.Errorf("AAC-LC access unit exceeds the packet limit")
	}
	count := 0
	var seen uint8
	var last audioElement
	random := d.random
	defer func() {
		if err != nil {
			d.random = random
		}
	}()
	for b.Err == nil {
		id := b.Int(3)
		switch id {
		case endBlock:
			b.Align()
			if b.Err != nil {
				return b.Err
			}
			if count != len(d.elements) {
				return errInvalidElement
			}
			if b.Pos != len(packet)*8 {
				return errors.New("trailing data after AAC-LC raw data block")
			}
			return nil
		case singleChannel, channelPair, lfeChannel:
			if b.Err != nil {
				break
			}
			tag := b.Int(4)
			if b.Err != nil {
				return b.Err
			}
			index := count
			if d.tagged {
				index = slices.IndexFunc(d.elements, func(e audioElement) bool {
					return e.id == id && e.tag == tag
				})
			}
			if index < 0 || index >= len(d.elements) || d.elements[index].id != id || seen&(1<<index) != 0 {
				return errInvalidElement
			}
			last = d.elements[index]
			seen |= 1 << index
			count++
			d.readElement(&b, last, reconstruct)
		case couplingChannel:
			return unsupported("AAC-LC coupling channel element")
		case dataStream:
			skipDataStream(&b)
		case programConfig:
			skipProgramConfig(&b)
		case fill:
			d.readFill(&b, last)
		}
	}
	return b.Err
}

func (d *Decoder) readElement(b *bitReader, element audioElement, reconstruct bool) {
	left := &d.streams[element.first]
	if element.width == 1 {
		left.read(b, d.rateIndex, nil, false, reconstruct)
		if b.Err == nil && reconstruct {
			d.spatialize(left, nil, nil, 0)
		}
		return
	}
	right := &d.streams[element.first+1]
	var shared *windowInfo
	var mask [8][64]bool
	var mode int
	if b.Int(1) != 0 {
		info := readWindowInfo(b, d.rateIndex)
		shared = &info
		mode = b.Int(2)
		if mode == 3 {
			b.Err = errInvalidElement
			return
		}
		if mode == 1 {
			for group := range info.count {
				for band := range info.maxSFB {
					mask[group][band] = b.Int(1) != 0
				}
			}
		}
	}
	left.read(b, d.rateIndex, shared, false, reconstruct)
	right.read(b, d.rateIndex, shared, shared != nil, reconstruct)
	if b.Err != nil || !reconstruct {
		return
	}
	if shared == nil {
		d.spatialize(left, nil, nil, 0)
		d.spatialize(right, nil, nil, 0)
		return
	}
	d.spatialize(left, right, &mask, mode)
}

func skipDataStream(b *bitReader) {
	b.Skip(4)
	aligned := b.Int(1) != 0
	count := b.Int(8)
	if count == 255 {
		count += b.Int(8)
	}
	if aligned {
		b.Align()
	}
	b.Skip(8 * count)
}

func skipProgramConfig(b *bitReader) {
	b.Skip(10) // instance tag, object type, sampling frequency index
	front, side, back := b.Int(4), b.Int(4), b.Int(4)
	lfe, associated, coupling := b.Int(2), b.Int(3), b.Int(4)
	if b.Int(1) != 0 {
		b.Skip(4)
	}
	if b.Int(1) != 0 {
		b.Skip(4)
	}
	if b.Int(1) != 0 {
		b.Skip(3)
	}
	b.Skip(5*(front+side+back+coupling) + 4*(lfe+associated))
	b.Align()
	b.Skip(8 * b.Int(8))
}

func (d *Decoder) readFill(b *bitReader, last audioElement) {
	count := b.Int(4)
	if count == 15 {
		count += b.Int(8) - 1
	}
	if count == 0 || b.Err != nil {
		return
	}
	if b.Pos+8*count > 8*len(b.Data) {
		b.Skip(8 * count)
		return
	}
	data := make([]byte, count)
	for i := range data {
		data[i] = byte(b.Int(8))
	}
	d.extensions = append(d.extensions, Extension{
		FirstChannel: last.first,
		Channels:     last.width,
		Data:         data,
	})
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", media.ErrUnsupported, errors.ErrUnsupported, fmt.Sprintf(format, args...))
}
