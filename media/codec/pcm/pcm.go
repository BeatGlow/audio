package pcm

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Codec is a PCM storage form. Its value is the codec ID. Pass one of the
// constants below to media.NewWriter.
type Codec media.CodecID

// Codecs, one per storage form.
const (
	U8    Codec = "pcm-u8"
	S8    Codec = "pcm-s8"
	S16LE Codec = "pcm-s16le"
	S16BE Codec = "pcm-s16be"
	S24LE Codec = "pcm-s24le"
	S24BE Codec = "pcm-s24be"
	S32LE Codec = "pcm-s32le"
	S32BE Codec = "pcm-s32be"
	F32LE Codec = "pcm-f32le"
	F32BE Codec = "pcm-f32be"
	F64LE Codec = "pcm-f64le"
	F64BE Codec = "pcm-f64be"
)

// packetBytes is the target size of an encoded packet.
const packetBytes = 32 << 10

// codec describes one storage form. It decodes and encodes.
type codec struct {
	id    media.CodecID
	kind  audio.Kind
	width int // Storage bytes per sample.
	big   bool
}

var codecs = []codec{
	{media.CodecID(U8), audio.UnsignedPCM, 1, false},
	{media.CodecID(S8), audio.SignedPCM, 1, false},
	{media.CodecID(S16LE), audio.SignedPCM, 2, false},
	{media.CodecID(S16BE), audio.SignedPCM, 2, true},
	{media.CodecID(S24LE), audio.SignedPCM, 3, false},
	{media.CodecID(S24BE), audio.SignedPCM, 3, true},
	{media.CodecID(S32LE), audio.SignedPCM, 4, false},
	{media.CodecID(S32BE), audio.SignedPCM, 4, true},
	{media.CodecID(F32LE), audio.FloatPCM, 4, false},
	{media.CodecID(F32BE), audio.FloatPCM, 4, true},
	{media.CodecID(F64LE), audio.FloatPCM, 8, false},
	{media.CodecID(F64BE), audio.FloatPCM, 8, true},
}

func init() {
	for _, c := range codecs {
		media.RegisterCodec(Codec(c.id))
	}
}

var (
	_ media.DecodeCodec = S16LE
	_ media.EncodeCodec = S16LE
)

// ID implements media.Codec.
func (c Codec) ID() media.CodecID { return media.CodecID(c) }

// form returns the storage form the codec names.
func (c Codec) form() (codec, error) {
	for _, f := range codecs {
		if f.id == media.CodecID(c) {
			return f, nil
		}
	}
	return codec{}, fmt.Errorf("pcm: %w: codec %q", media.ErrUnsupported, string(c))
}

// NewDecoder implements media.DecodeCodec.
func (c Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	f, err := c.form()
	if err != nil {
		return nil, err
	}
	return f.NewDecoder(ctx, s)
}

// NewEncoder implements media.EncodeCodec.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	f, err := c.form()
	if err != nil {
		return nil, err
	}
	return f.NewEncoder(ctx, pcm, o)
}

func (c codec) order() binary.ByteOrder {
	if c.big {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

// check validates a PCM format against the storage form and returns the
// shift that left-justifies valid bits.
func (c codec) check(f audio.Format) (shift uint, err error) {
	e := f.Encoding
	switch {
	case len(f.Layout) == 0 || f.RateHz <= 0:
		return 0, fmt.Errorf("%w: %s needs a channel layout and a sample rate", audio.ErrFormat, c.id)
	case e.Kind != c.kind:
		return 0, fmt.Errorf("%w: %s does not hold encoding kind %d", audio.ErrFormat, c.id, e.Kind)
	case c.kind == audio.FloatPCM && e.Bits != c.width*8:
		return 0, fmt.Errorf("%w: %s needs %d-bit float", audio.ErrFormat, c.id, c.width*8)
	case c.kind != audio.FloatPCM && (e.Bits < 1 || e.Bits > c.width*8):
		return 0, fmt.Errorf("%w: %s cannot hold %d valid bits", audio.ErrFormat, c.id, e.Bits)
	}
	if c.kind == audio.FloatPCM {
		return 0, nil
	}
	return uint(c.width*8 - e.Bits), nil
}

// planes lends planar storage that grows to the largest block seen.
type planes[T audio.Sample] struct {
	backing []T
	view    audio.Buffer[T]
	block   audio.Block // view boxed once. Boxing a slice allocates.
}

func (p *planes[T]) get(channels, frames int) audio.Buffer[T] {
	need := channels * frames
	if cap(p.backing) < need {
		p.backing = make([]T, need)
	}
	if p.view == nil {
		p.view = make(audio.Buffer[T], channels)
		p.block = p.view
	}
	for ch := range p.view {
		p.view[ch] = p.backing[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return p.view
}

// NewDecoder opens a decoder for the storage form.
func (c codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	shift, err := c.check(s.Format)
	if err != nil {
		return nil, err
	}
	d := &decoder{codec: c, format: s.Format.Clone(), shift: shift, channels: len(s.Format.Layout)}
	d.frameBytes = d.channels * c.width
	if useTile(c.kind, c.width, d.channels, false) {
		d.tmp = make([]int32, tileSamples)
	}
	return d, nil
}

type decoder struct {
	codec
	format     audio.Format
	shift      uint
	channels   int
	frameBytes int
	tmp        []int32 // The tile of the tiled path, or nil for the strided path.

	ints planes[int32]
	f32  planes[float32]
	f64  planes[float64]
}

func (d *decoder) PCMFormat() audio.Format             { return d.format.Clone() }
func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Reset() error                        { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if len(p.Data)%d.frameBytes != 0 {
		return fmt.Errorf("media: %s packet of %d bytes is not a whole number of %d-byte frames: %w",
			d.id, len(p.Data), d.frameBytes, io.ErrUnexpectedEOF)
	}
	frames := len(p.Data) / d.frameBytes
	if frames == 0 {
		return nil
	}
	switch {
	case d.kind != audio.FloatPCM:
		block := d.ints.get(d.channels, frames)
		d.unpackInt(block, p.Data)
		if d.shift != 0 {
			for _, plane := range block {
				for i := range plane {
					plane[i] >>= d.shift
				}
			}
		}
		return emit(d.ints.block)
	case d.width == 4:
		block := d.f32.get(d.channels, frames)
		order := d.order()
		for ch, dst := range block {
			src := p.Data[ch*4:]
			for i := range dst {
				dst[i] = math.Float32frombits(order.Uint32(src[i*d.frameBytes:]))
			}
		}
		return emit(d.f32.block)
	default:
		block := d.f64.get(d.channels, frames)
		order := d.order()
		for ch, dst := range block {
			src := p.Data[ch*8:]
			for i := range dst {
				dst[i] = math.Float64frombits(order.Uint64(src[i*d.frameBytes:]))
			}
		}
		return emit(d.f64.block)
	}
}

func (d *decoder) unpackInt(block audio.Buffer[int32], src []byte) {
	if d.tmp != nil {
		d.unpackTiled(block, src)
		return
	}
	d.unpackStrided(block, src)
}

// NewEncoder opens an encoder for the storage form.
func (c codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	shift, err := c.check(pcm)
	if err != nil {
		return nil, err
	}
	channels := len(pcm.Layout)
	frameBytes := channels * c.width
	e := &encoder{
		codec:      c,
		format:     pcm.Clone(),
		shift:      shift,
		channels:   channels,
		frameBytes: frameBytes,
		perPacket:  max(1, packetBytes/frameBytes),
		declared:   media.NoTime,
	}
	if o.FramesKnown {
		e.declared = o.Frames
	}
	e.buf = make([]byte, e.perPacket*frameBytes)
	if useTile(c.kind, c.width, channels, true) {
		e.tmp = make([]int32, tileSamples)
	}
	return e, nil
}

type encoder struct {
	codec
	format     audio.Format
	shift      uint
	channels   int
	frameBytes int
	perPacket  int
	declared   int64

	buf   []byte
	tmp   []int32 // The tile of the tiled path, or nil for the strided path.
	fill  int     // Frames in buf.
	total int64   // Frames emitted or buffered.
	done  bool
}

func (e *encoder) Stream() media.Stream {
	frames := e.declared
	if e.done {
		frames = e.total
	}
	return media.Stream{
		Codec:    e.id,
		Format:   e.format.Clone(),
		TimeBase: e.format.RateHz,
		Frames:   frames,
	}
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	switch b := pcm.(type) {
	case audio.Buffer[int32]:
		if e.kind != audio.SignedPCM {
			return e.badBlock(pcm)
		}
		return encodeBlock(e, b, emit, packInt[int32])
	case audio.Buffer[uint32]:
		if e.kind != audio.UnsignedPCM {
			return e.badBlock(pcm)
		}
		return encodeBlock(e, b, emit, packInt[uint32])
	case audio.Buffer[float32]:
		if e.kind != audio.FloatPCM || e.width != 4 {
			return e.badBlock(pcm)
		}
		return encodeBlock(e, b, emit, packFloat32)
	case audio.Buffer[float64]:
		if e.kind != audio.FloatPCM || e.width != 8 {
			return e.badBlock(pcm)
		}
		return encodeBlock(e, b, emit, packFloat64)
	default:
		return e.badBlock(pcm)
	}
}

// encodeBlock packs b into the packet buffer, emitting each full packet.
func encodeBlock[T audio.Sample](
	e *encoder, b audio.Buffer[T], emit func(media.Packet) error,
	pack func(e *encoder, dst []byte, src audio.Buffer[T], off, n int),
) error {
	if b.Channels() != e.channels {
		return fmt.Errorf("%w: %s block has %d channels, want %d", audio.ErrFormat, e.id, b.Channels(), e.channels)
	}
	frames := b.Frames()
	for off := 0; off < frames; {
		n := min(frames-off, e.perPacket-e.fill)
		pack(e, e.buf[e.fill*e.frameBytes:], b, off, n)
		e.fill += n
		off += n
		if e.fill == e.perPacket {
			if err := e.emitPacket(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *encoder) badBlock(b audio.Block) error {
	return fmt.Errorf("%w: %s cannot encode a %T block", audio.ErrFormat, e.id, b)
}

func (e *encoder) emitPacket(emit func(media.Packet) error) error {
	n := e.fill
	e.fill = 0
	err := emit(media.Packet{
		Data:     e.buf[:n*e.frameBytes],
		PTS:      e.total,
		Duration: int64(n),
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	})
	e.total += int64(n)
	return err
}

func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.fill > 0 {
		if err := e.emitPacket(emit); err != nil {
			return err
		}
	}
	e.done = true
	return nil
}

// packInt stores integer planes left-justified, interleaved.
func packInt[T int32 | uint32](e *encoder, dst []byte, src audio.Buffer[T], off, n int) {
	if e.tmp != nil {
		packTiled(e, dst, src, off, n)
		return
	}
	packStrided(e, dst, src, off, n)
}

func packFloat32(e *encoder, dst []byte, src audio.Buffer[float32], off, n int) {
	order := e.order()
	for ch, plane := range src {
		out := dst[ch*4:]
		for i, v := range plane[off : off+n] {
			order.PutUint32(out[i*e.frameBytes:], math.Float32bits(v))
		}
	}
}

func packFloat64(e *encoder, dst []byte, src audio.Buffer[float64], off, n int) {
	order := e.order()
	for ch, plane := range src {
		out := dst[ch*8:]
		for i, v := range plane[off : off+n] {
			order.PutUint64(out[i*e.frameBytes:], math.Float64bits(v))
		}
	}
}
