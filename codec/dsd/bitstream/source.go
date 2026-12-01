package bitstream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/header"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/tag"
)

// DSDBitOrder is the order in which each byte of a raw input stores its bits.
type DSDBitOrder uint8

const (
	DSDMSBFirst DSDBitOrder = iota + 1
	DSDLSBFirst
)

// OpenRawDSD normalizes headerless, channel-interleaved DSD to MSB first.
// SampleCount gives the exact number of one-bit samples per channel.
// The caller keeps input open and owns it after Close.
func OpenRawDSD(ctx context.Context, input io.Reader, format audio.DSDFormat, order DSDBitOrder) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil || (order != DSDMSBFirst && order != DSDLSBFirst) {
		return nil, fmt.Errorf("%w: invalid raw DSD input or bit order", audio.ErrFormat)
	}
	size, err := dsdByteSize(format)
	if err != nil {
		return nil, err
	}
	return newDSDSource(ctx, input, format, size, order == DSDLSBFirst, nil), nil
}

// OpenDSD opens DSF, DSDIFF, or WavPack DSD and exposes the original packed
// bits for native playback. Use [OpenSACD] for a Super Audio CD image.
// The caller keeps input open and owns it after Close.
func OpenDSD(ctx context.Context, input io.Reader) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, audio.ErrUnsupportedFormat
	}
	stream := bufio.NewReader(contextReader{ctx: ctx, Reader: input})
	prefix, err := stream.Peek(4)
	if err != nil {
		return nil, err
	}
	switch string(prefix) {
	case "wvpk":
		return dsd.OpenWavPackDSD(ctx, stream)
	case header.DSFSignature, "FRM8":
		kind, err := header.StreamContainer(stream, prefix)
		if errors.Is(err, header.ErrUnsupported) {
			return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
		}
		if err != nil {
			return nil, err
		}
		info, err := readDSDHeader(&dsdStreamHeader{input: stream}, math.MaxInt64, kind)
		if err != nil {
			return nil, err
		}
		return openPackedDSD(ctx, stream, info)
	default:
		return nil, audio.ErrUnsupportedFormat
	}
}

// DecodeDSD converts a packed DSD source to typed PCM at rateHz, or the
// default family rate when rateHz is zero. The decoder owns source on success.
func DecodeDSD[T audio.Sample](ctx context.Context, source audio.DSDSource, rateHz int) (audio.Decoder[T], error) {
	backend, err := dsdSourceBackend(ctx, source, rateHz)
	if err != nil {
		return nil, err
	}
	return audio.NewDecoderFromBackend[T](ctx, backend)
}

func dsdSourceBackend(ctx context.Context, source audio.DSDSource, rate int) (audio.DecodeBackend, error) {
	if ctx == nil {
		return audio.DecodeBackend{}, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, err
	}
	if source == nil || rate < 0 {
		return audio.DecodeBackend{}, fmt.Errorf("%w: invalid DSD source or PCM rate", audio.ErrFormat)
	}
	format := source.DSDFormat()
	if _, err := dsdByteSize(format); err != nil {
		return audio.DecodeBackend{}, err
	}
	d, err := newDSDDecoder(ctx, source, dsdHeader{
		Info:   header.Info{Rate: format.RateHz, Samples: uint64(format.SampleCount)},
		layout: slices.Clone(format.Layout),
	}, rate)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	backend := audio.DecodeBackend{
		Format: d.PCMFormat(), Read: d.NextBlock, Close: source.Close, FrameCount: d.FrameCount,
	}
	if source, ok := source.(interface{ Metadata() tag.Metadata }); ok {
		backend.Metadata = source.Metadata
	}
	if input, ok := source.(io.ReadSeeker); ok {
		backend.SeekFrame = (&seekableDSD{dsdDecoder: d, input: input}).SeekFrame
	}
	return backend, nil
}

func openPackedDSDPCM(ctx context.Context, input io.Reader, info dsdHeader, rate int) (PCMDecoder, error) {
	source, err := openPackedDSD(ctx, input, info)
	if err != nil {
		return nil, err
	}
	return openDSDPCM(ctx, source, rate)
}

func openDSDPCM(ctx context.Context, source audio.DSDSource, rate int) (PCMDecoder, error) {
	backend, err := dsdSourceBackend(ctx, source, rate)
	if err != nil {
		return nil, errors.Join(err, source.Close())
	}
	return &dsdPCMBackend{backend: backend}, nil
}

type dsdPCMBackend struct{ backend audio.DecodeBackend }

func (d *dsdPCMBackend) PCMFormat() audio.Format   { return d.backend.Format.Clone() }
func (d *dsdPCMBackend) NextBlock() (any, error)   { return d.backend.Read() }
func (d *dsdPCMBackend) FrameCount() (int64, bool) { return d.backend.FrameCount() }
func (d *dsdPCMBackend) BufferedInput() int        { return 0 }
func (d *dsdPCMBackend) Close() error              { return d.backend.Close() }

func dsdByteSize(format audio.DSDFormat) (int64, error) {
	channels := len(format.Layout)
	if format.RateHz <= 0 || uint64(format.RateHz) > math.MaxUint32 ||
		!header.SupportedRate(uint32(format.RateHz)) || format.SampleCount < 0 ||
		channels < 1 || channels > header.MaxChannels {
		return 0, fmt.Errorf("%w: invalid DSD format", audio.ErrFormat)
	}
	if err := audio.ValidateFormat[float64](audio.Format{
		RateHz: format.RateHz, Layout: format.Layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}); err != nil {
		return 0, err
	}
	size := header.CeilDiv(uint64(format.SampleCount), 8)
	if size > uint64(math.MaxInt64)/uint64(channels) {
		return 0, fmt.Errorf("%w: packed DSD size overflows", audio.ErrFormat)
	}
	return int64(size) * int64(channels), nil
}

type packedDSDSource struct {
	ctx       context.Context
	input     io.Reader
	format    audio.DSDFormat
	remaining int64
	lsb       bool
	close     func() error
	closed    bool
}

func newDSDSource(ctx context.Context, input io.Reader, format audio.DSDFormat, size int64, lsb bool, closeInput func() error) *packedDSDSource {
	format.Layout = slices.Clone(format.Layout)
	return &packedDSDSource{ctx: ctx, input: input, format: format, remaining: size, lsb: lsb, close: closeInput}
}

func (s *packedDSDSource) DSDFormat() audio.DSDFormat {
	format := s.format
	format.Layout = slices.Clone(format.Layout)
	return format
}

func (s *packedDSDSource) Read(p []byte) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if s.remaining == 0 {
		return 0, io.EOF
	}
	n, err := s.input.Read(p[:min(int64(len(p)), s.remaining)])
	s.remaining -= int64(n)
	if s.lsb {
		for i := range p[:n] {
			p[i] = bits.Reverse8(p[i])
		}
	}
	if errors.Is(err, io.EOF) && s.remaining != 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (s *packedDSDSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.close != nil {
		return s.close()
	}
	return nil
}

func openPackedDSD(ctx context.Context, input io.Reader, info dsdHeader) (audio.DSDSource, error) {
	if info.Samples > math.MaxInt64 {
		return nil, fmt.Errorf("%w: DSD sample count overflows", audio.ErrFormat)
	}
	format := audio.DSDFormat{RateHz: info.Rate, Layout: info.layout, SampleCount: int64(info.Samples)}
	size, err := dsdByteSize(format)
	if err != nil {
		return nil, err
	}
	if info.DSTEnd != 0 {
		input, err = openDSTDSD(input, info)
		if err != nil {
			return nil, err
		}
	} else if info.Blocked {
		group := header.DSFBlockBytes * len(info.layout)
		input = &dsfInterleaver{input: input, channels: len(info.layout), planar: make([]byte, group), packed: make([]byte, group)}
	}
	return newDSDSource(ctx, input, format, size, info.LSBFirst, nil), nil
}

type dsfInterleaver struct {
	input                   io.Reader
	channels                int
	planar, packed, pending []byte
}

func (r *dsfInterleaver) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		if _, err := io.ReadFull(r.input, r.planar); err != nil {
			return 0, err
		}
		for i := range header.DSFBlockBytes {
			for ch := range r.channels {
				r.packed[i*r.channels+ch] = r.planar[ch*header.DSFBlockBytes+i]
			}
		}
		r.pending = r.packed
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
