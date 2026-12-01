package aiff

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

type Decoder struct {
	ctx        context.Context
	input      *io.SectionReader
	format     audio.Format
	pcm        planarPCM
	raw        [32 << 10]byte
	remaining  int64
	skipFrames int
}

// Open prepares AIFF or AIFF-C PCM decoding.
func Open(ctx context.Context, stream *io.SectionReader, compressed bool) (*Decoder, error) {
	var common [22]byte
	n := iff.ReadChunk(stream, stream.Size(), "COMM", binary.BigEndian, common[:])
	if n < 18 || compressed && n < len(common) {
		return nil, io.ErrUnexpectedEOF
	}
	channels := int(binary.BigEndian.Uint16(common[:]))
	rate := aiffSampleRate(common[:])
	if channels < 1 || channels > MaxChannels || rate == 0 {
		return nil, audio.ErrUnsupportedFormat
	}
	var compression string
	if compressed {
		compression = string(common[18:])
	}
	pcm, ok := aiffSampleEncoding(compression, int(binary.BigEndian.Uint16(common[6:])))
	if !ok {
		return nil, audio.ErrUnsupportedFormat
	}
	pcm.channels = channels
	offset, length := iff.ChunkBounds(stream, stream.Size(), "SSND", binary.BigEndian)
	var sound [8]byte
	if length < int64(len(sound)) {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := stream.ReadAt(sound[:], offset); err != nil {
		return nil, err
	}
	skip := int64(len(sound)) + int64(binary.BigEndian.Uint32(sound[:]))
	// COMM counts frames for PCM and G.711, and packet groups for IMA4.
	dataBytes := int64(binary.BigEndian.Uint32(common[2:])) * int64(pcm.packetBytes())
	if skip > length || dataBytes > length-skip {
		return nil, io.ErrUnexpectedEOF
	}
	var channelChunk [MaxChannelChunkSize]byte
	layoutSize := iff.ReadChunk(stream, stream.Size(), ChannelChunk, binary.BigEndian, channelChunk[:])
	layout := DecodeLayout(channelChunk[:layoutSize], channels)
	if layout == nil {
		layout = DefaultLayout(channels)
	}
	return &Decoder{
		ctx:       ctx,
		input:     io.NewSectionReader(stream, offset+skip, dataBytes),
		remaining: dataBytes,
		format:    audio.Format{RateHz: rate, Layout: layout, Encoding: pcm.encoding},
		pcm:       pcm,
	}, nil
}

// DefaultLayout reports the default AIFF channel order.
func DefaultLayout(channels int) audio.Layout {
	if channels == 6 {
		return audio.Layout{
			audio.FrontLeft,
			audio.FrontLeftOfCenter,
			audio.FrontCenter,
			audio.FrontRight,
			audio.FrontRightOfCenter,
			audio.BackCenter,
		}
	}
	return audio.LayoutFromMask(channels, 0)
}

func aiffSampleRate(common []byte) int {
	exponent := int(binary.BigEndian.Uint16(common[8:10]))
	if exponent < 16_383 || exponent > 16_402 {
		return 0
	}
	rate := math.Ldexp(float64(binary.BigEndian.Uint64(common[10:18])), exponent-16_383-63)
	sampleRate := int(rate)
	if sampleRate < 1 || sampleRate > maxSampleRate {
		return 0
	}
	return sampleRate
}

// Inspect returns the encoded PCM mapping and on-disk sample rate.
func Inspect(file io.ReaderAt, size int64, compressed bool) (string, int) {
	var common [22]byte
	n := iff.ReadChunk(file, size, "COMM", binary.BigEndian, common[:])
	if n < 18 || compressed && n < len(common) {
		return "", 0
	}
	var compression string
	if compressed {
		compression = string(common[18:])
	}
	pcm, ok := aiffSampleEncoding(compression, int(binary.BigEndian.Uint16(common[6:])))
	if !ok {
		return "", 0
	}
	return pcm.codec, aiffSampleRate(common[:])
}

func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }
func (d *Decoder) CanSeek() bool           { return true }
func (d *Decoder) Close() error            { return nil }

func (d *Decoder) FrameCount() (int64, bool) {
	return d.input.Size() / int64(d.pcm.packetBytes()) * int64(d.pcm.packetFrames()), true
}

func (d *Decoder) SeekFrame(frame int64) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	count, _ := d.FrameCount()
	if frame < 0 || frame > count {
		return errors.New("AIFF frame seek outside source")
	}
	packetFrames := int64(d.pcm.packetFrames())
	offset := frame / packetFrames * int64(d.pcm.packetBytes())
	if _, err := d.input.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	d.remaining = d.input.Size() - offset
	d.skipFrames = int(frame % packetFrames)
	return nil
}

func (d *Decoder) NextBlock() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.remaining == 0 {
		return nil, io.EOF
	}
	stride := d.pcm.packetBytes()
	target := d.raw[:min(int64(len(d.raw)/stride*stride), d.remaining)]
	_, err := io.ReadFull(d.input, target)
	if ctxErr := d.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	d.remaining -= int64(len(target))
	if d.pcm.ima4 {
		block, err := d.pcm.unpackIMA4(target, d.skipFrames)
		d.skipFrames = 0
		return block, err
	}
	return d.pcm.unpack(target), nil
}

func aiffSampleEncoding(compression string, bits int) (planarPCM, bool) {
	pcm := planarPCM{
		encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
		order:    binary.BigEndian,
		codec:    header.Identifier,
	}
	switch compression {
	case "", "NONE", "twos":
	case "sowt":
		pcm.order = binary.LittleEndian
	case "fl32", "FL32":
		pcm.encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	case "fl64", "FL64":
		pcm.encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 64}
	case "alaw", "ALAW":
		pcm.codec = header.ALawIdentifier
		pcm.compand = iffchunks.DecodeALaw
		pcm.encoding.Bits = 16
	case "ulaw", "ULAW":
		pcm.codec = header.MuLawIdentifier
		pcm.compand = iffchunks.DecodeMuLaw
		pcm.encoding.Bits = 16
	case "ima4":
		pcm.codec = IMA4CodecName
		pcm.ima4 = true
		pcm.encoding.Bits = 16
	default:
		return planarPCM{}, false
	}
	return pcm, pcm.encoding.Kind == audio.FloatPCM || pcm.encoding.Bits >= 1 && pcm.encoding.Bits <= 32
}

type planarPCM struct {
	channels int
	encoding audio.Encoding
	order    binary.ByteOrder
	codec    string
	compand  func(byte) int32
	ima4     bool
	block    any
}

func (p *planarPCM) sampleBytes() int {
	if p.compand != nil {
		return 1
	}
	return (p.encoding.Bits + 7) / 8
}

func (p *planarPCM) frameBytes() int { return p.channels * p.sampleBytes() }

func (p *planarPCM) packetBytes() int {
	if p.ima4 {
		return p.channels * IMA4Bytes
	}
	return p.frameBytes()
}

func (p *planarPCM) packetFrames() int {
	if p.ima4 {
		return IMA4Frames
	}
	return 1
}

func (p *planarPCM) unpackIMA4(data []byte, skip int) (audio.Buffer[int32], error) {
	stride := p.packetBytes()
	groups := len(data) / stride
	planes, _ := p.block.(audio.Buffer[int32])
	planes = resizePlanes(planes, p.channels, groups*IMA4Frames)
	p.block = planes
	for group := range groups {
		for ch, plane := range planes {
			at := group*stride + ch*IMA4Bytes
			first := group * IMA4Frames
			if err := DecodeIMA4Packet(plane[first:first+IMA4Frames], data[at:at+IMA4Bytes]); err != nil {
				return nil, err
			}
		}
	}
	if skip == 0 {
		return planes, nil
	}
	view := make(audio.Buffer[int32], len(planes))
	for ch, plane := range planes {
		view[ch] = plane[skip:]
	}
	return view, nil
}

func (p *planarPCM) unpack(data []byte) any {
	stride := p.packetBytes()
	width := p.sampleBytes()
	frames := len(data) / stride
	switch {
	case p.encoding.Kind == audio.FloatPCM && width == 8:
		planes, _ := p.block.(audio.Buffer[float64])
		planes = resizePlanes(planes, p.channels, frames)
		p.block = planes
		for ch, dst := range planes {
			for i := range dst {
				dst[i] = math.Float64frombits(p.order.Uint64(data[i*stride+ch*width:]))
			}
		}
	case p.encoding.Kind == audio.FloatPCM:
		planes, _ := p.block.(audio.Buffer[float32])
		planes = resizePlanes(planes, p.channels, frames)
		p.block = planes
		for ch, dst := range planes {
			for i := range dst {
				dst[i] = math.Float32frombits(p.order.Uint32(data[i*stride+ch*width:]))
			}
		}
	case p.compand != nil:
		planes, _ := p.block.(audio.Buffer[int32])
		planes = resizePlanes(planes, p.channels, frames)
		p.block = planes
		for ch, dst := range planes {
			for i := range dst {
				dst[i] = p.compand(data[i*stride+ch])
			}
		}
	default:
		planes, _ := p.block.(audio.Buffer[int32])
		planes = resizePlanes(planes, p.channels, frames)
		p.block = planes
		for ch, dst := range planes {
			for i := range dst {
				offset := i*stride + ch*width
				// AIFF PCM is left-justified within whole bytes.
				dst[i] = p.unpackInt(data[offset:offset+width]) >> (width*8 - p.encoding.Bits)
			}
		}
	}
	return p.block
}

func (p *planarPCM) unpackInt(data []byte) int32 {
	switch len(data) {
	case 1:
		if p.encoding.Kind == audio.UnsignedPCM {
			return int32(data[0])
		}
		return int32(int8(data[0]))
	case 2:
		return int32(int16(p.order.Uint16(data)))
	case 3:
		if p.order == binary.LittleEndian {
			return int32(uint32(p.order.Uint16(data))<<8|uint32(data[2])<<24) >> 8
		}
		return int32(uint32(p.order.Uint16(data))<<16|uint32(data[2])<<8) >> 8
	default:
		return int32(p.order.Uint32(data))
	}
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
