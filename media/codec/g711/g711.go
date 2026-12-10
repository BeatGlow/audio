package g711

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Codec is a G.711 companding law. Its value is the codec ID. Pass ALaw or
// MuLaw to media.NewWriter.
type Codec media.CodecID

// Codecs.
const (
	ALaw  Codec = "alaw"
	MuLaw Codec = "mulaw"
)

// packetBytes is the target size of an encoded packet.
const packetBytes = 32 << 10

type codec struct {
	id     media.CodecID
	expand func(byte) int32
	encode func(int32) byte
}

func init() {
	media.RegisterCodec(ALaw)
	media.RegisterCodec(MuLaw)
}

var (
	_ media.DecodeCodec = ALaw
	_ media.EncodeCodec = ALaw
)

// ID implements media.Codec.
func (c Codec) ID() media.CodecID { return media.CodecID(c) }

// law returns the tables of the companding law the codec names.
func (c Codec) law() (codec, error) {
	switch c {
	case ALaw:
		return codec{media.CodecID(ALaw), decodeALaw, encodeALaw}, nil
	case MuLaw:
		return codec{media.CodecID(MuLaw), decodeMuLaw, encodeMuLaw}, nil
	}
	return codec{}, fmt.Errorf("g711: %w: codec %q", media.ErrUnsupported, string(c))
}

// NewDecoder implements media.DecodeCodec. The decoded format is the
// stream's rate and layout with signed 16-bit samples.
func (c Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	l, err := c.law()
	if err != nil {
		return nil, err
	}
	return l.NewDecoder(ctx, s)
}

// NewEncoder implements media.EncodeCodec.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	l, err := c.law()
	if err != nil {
		return nil, err
	}
	return l.NewEncoder(ctx, pcm, o)
}

func (c codec) pcmFormat(f audio.Format) (audio.Format, error) {
	if len(f.Layout) == 0 || f.RateHz <= 0 {
		return audio.Format{}, fmt.Errorf("%w: %s needs a channel layout and a sample rate", audio.ErrFormat, c.id)
	}
	f = f.Clone()
	f.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	return f, nil
}

// NewDecoder opens a decoder for the law.
func (c codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	format, err := c.pcmFormat(s.Format)
	if err != nil {
		return nil, err
	}
	d := &decoder{id: c.id, format: format, channels: len(format.Layout)}
	for i := range d.table {
		d.table[i] = c.expand(byte(i))
	}
	return d, nil
}

type decoder struct {
	id       media.CodecID
	format   audio.Format
	channels int
	table    [256]int32

	backing []int32
	view    audio.Buffer[int32]
}

func (d *decoder) PCMFormat() audio.Format             { return d.format.Clone() }
func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Reset() error                        { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if len(p.Data)%d.channels != 0 {
		return fmt.Errorf("media: %s packet of %d bytes is not a whole number of %d-byte frames: %w",
			d.id, len(p.Data), d.channels, io.ErrUnexpectedEOF)
	}
	frames := len(p.Data) / d.channels
	if frames == 0 {
		return nil
	}
	if cap(d.backing) < frames*d.channels {
		d.backing = make([]int32, frames*d.channels)
	}
	if d.view == nil {
		d.view = make(audio.Buffer[int32], d.channels)
	}
	for ch := range d.view {
		d.view[ch] = d.backing[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	table, src := &d.table, p.Data
	switch d.channels {
	case 1:
		for i, code := range src {
			d.view[0][i] = table[code]
		}
	case 2:
		left, right := d.view[0], d.view[1][:len(d.view[0])]
		for i := range left {
			left[i], right[i] = table[src[2*i]], table[src[2*i+1]]
		}
	default:
		for ch, dst := range d.view {
			for i := range dst {
				dst[i] = table[src[i*d.channels+ch]]
			}
		}
	}
	return emit(d.view)
}

// NewEncoder opens an encoder for the law. The input must be signed 16-bit
// PCM.
func (c codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if _, err := c.pcmFormat(pcm); err != nil {
		return nil, err
	}
	if pcm.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		return nil, fmt.Errorf("%w: %s requires signed 16-bit PCM input", audio.ErrFormat, c.id)
	}
	channels := len(pcm.Layout)
	e := &encoder{
		codec:     c,
		format:    pcm.Clone(),
		channels:  channels,
		perPacket: max(1, packetBytes/channels),
		declared:  media.NoTime,
	}
	if o.FramesKnown {
		e.declared = o.Frames
	}
	e.buf = make([]byte, e.perPacket*channels)
	return e, nil
}

type encoder struct {
	codec
	format    audio.Format
	channels  int
	perPacket int
	declared  int64

	buf   []byte
	fill  int
	total int64
	done  bool
}

func (e *encoder) Stream() media.Stream {
	frames := e.declared
	if e.done {
		frames = e.total
	}
	return media.Stream{Codec: e.id, Format: e.format.Clone(), TimeBase: e.format.RateHz, Frames: frames}
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	src, ok := pcm.(audio.Buffer[int32])
	if !ok || src.Channels() != e.channels {
		return fmt.Errorf("%w: %s cannot encode a %T block with %d channels", audio.ErrFormat, e.id, pcm, pcm.Channels())
	}
	frames := src.Frames()
	for off := 0; off < frames; {
		n := min(frames-off, e.perPacket-e.fill)
		for ch, plane := range src {
			out := e.buf[e.fill*e.channels+ch:]
			for i, v := range plane[off : off+n] {
				out[i*e.channels] = e.encode(v)
			}
		}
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

func (e *encoder) emitPacket(emit func(media.Packet) error) error {
	n := e.fill
	e.fill = 0
	err := emit(media.Packet{
		Data:     e.buf[:n*e.channels],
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
