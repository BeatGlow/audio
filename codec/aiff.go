package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
)

type aiffDecoder struct {
	ctx       context.Context
	input     *io.SectionReader
	format    audio.Format
	pcm       planarPCM
	raw       [32 << 10]byte
	remaining int64
}

func openAIFF(ctx context.Context, stream *io.SectionReader, compressed bool) (*aiffDecoder, error) {
	var common [22]byte
	n := mediaChunk(stream, stream.Size(), "COMM", binary.BigEndian, common[:])
	if n < 18 || compressed && n < len(common) {
		return nil, io.ErrUnexpectedEOF
	}
	channels := int(binary.BigEndian.Uint16(common[:]))
	rate := aiffSampleRate(common[:])
	if channels < 1 || channels > aiff.MaxChannels || rate == 0 {
		return nil, audio.ErrUnsupportedFormat
	}
	encoding := audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: int(binary.BigEndian.Uint16(common[6:])),
	}
	var order binary.ByteOrder = binary.BigEndian
	if compressed {
		encodingOrder, floatBits, ok := aifcPCMEncoding(string(common[18:]))
		if !ok {
			return nil, audio.ErrUnsupportedFormat
		}
		order = encodingOrder
		if floatBits != 0 {
			encoding = audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: floatBits,
			}
		}
	}
	if encoding.Kind != audio.FloatPCM && encoding.Bits != 8 && encoding.Bits != 16 && encoding.Bits != 24 && encoding.Bits != 32 {
		return nil, audio.ErrUnsupportedFormat
	}
	offset, length := mediaChunkBounds(stream, stream.Size(), "SSND", binary.BigEndian)
	var sound [8]byte
	if length < int64(len(sound)) {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := stream.ReadAt(sound[:], offset); err != nil {
		return nil, err
	}
	skip := int64(len(sound)) + int64(binary.BigEndian.Uint32(sound[:]))
	dataBytes := int64(binary.BigEndian.Uint32(common[2:])) * int64(channels) * int64(encoding.Bits/8)
	if skip > length || dataBytes > length-skip {
		return nil, io.ErrUnexpectedEOF
	}
	var channelChunk [aiff.MaxChannelChunkSize]byte
	layoutSize := mediaChunk(stream, stream.Size(), aiff.ChannelChunk, binary.BigEndian, channelChunk[:])
	layout := aiff.DecodeLayout(channelChunk[:layoutSize], channels)
	if layout == nil {
		layout = defaultAIFFLayout(channels)
	}
	return &aiffDecoder{
		ctx:       ctx,
		input:     io.NewSectionReader(stream, offset+skip, dataBytes),
		remaining: dataBytes,
		format:    audio.Format{RateHz: rate, Layout: layout, Encoding: encoding},
		pcm:       planarPCM{channels: channels, encoding: encoding, order: order},
	}, nil
}

func defaultAIFFLayout(channels int) audio.Layout {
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
	return sourceFormat(CodecPCM, int(rate)).SampleRateHz
}

func (d *aiffDecoder) PCMFormat() audio.Format { return d.format.Clone() }
func (d *aiffDecoder) Close() error            { return nil }

func (d *aiffDecoder) FrameCount() (int64, bool) {
	return d.input.Size() / int64(d.pcm.frameBytes()), true
}

func (d *aiffDecoder) SeekFrame(frame int64) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	count, _ := d.FrameCount()
	if frame < 0 || frame > count {
		return errors.New("AIFF frame seek outside source")
	}
	offset := frame * int64(d.pcm.frameBytes())
	if _, err := d.input.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	d.remaining = d.input.Size() - offset
	return nil
}

func (d *aiffDecoder) NextBlock() (any, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if d.remaining == 0 {
		return nil, io.EOF
	}
	stride := d.pcm.frameBytes()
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
	return d.pcm.unpack(target), nil
}

type planarPCM struct {
	channels int
	encoding audio.Encoding
	order    binary.ByteOrder
	block    any
}

func (p *planarPCM) frameBytes() int { return p.channels * (p.encoding.Bits / 8) }

func (p *planarPCM) unpack(data []byte) any {
	stride := p.frameBytes()
	width := p.encoding.Bits / 8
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
	default:
		planes, _ := p.block.(audio.Buffer[int32])
		planes = resizePlanes(planes, p.channels, frames)
		p.block = planes
		for ch, dst := range planes {
			for i := range dst {
				offset := i*stride + ch*width
				dst[i] = p.unpackInt(data[offset : offset+width])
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
