package ima4

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "ima4"

const (
	// FramesPerChannelPacket is the number of frames in one channel packet.
	FramesPerChannelPacket = aiff.IMA4Frames
	// BytesPerChannelPacket is the size of one channel packet.
	BytesPerChannelPacket = aiff.IMA4Bytes

	groupsPerPacket = 64
)

func init() { media.RegisterCodec(Codec{}) }

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

// Codec decodes and encodes IMA4 packets. The zero value is registered.
type Codec struct{}

func (Codec) ID() media.CodecID { return ID }

func pcmFormat(f audio.Format) (audio.Format, error) {
	if len(f.Layout) == 0 || f.RateHz <= 0 {
		return audio.Format{}, fmt.Errorf("%w: ima4 needs a channel layout and a sample rate", audio.ErrFormat)
	}
	f = f.Clone()
	f.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	return f, nil
}

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	format, err := pcmFormat(s.Format)
	if err != nil {
		return nil, err
	}
	return &decoder{format: format, channels: len(format.Layout)}, nil
}

type decoder struct {
	format   audio.Format
	channels int

	backing []int32
	view    audio.Buffer[int32]
}

func (d *decoder) PCMFormat() audio.Format             { return d.format.Clone() }
func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Reset() error                        { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	stride := d.channels * BytesPerChannelPacket
	if len(p.Data)%stride != 0 {
		return fmt.Errorf("media: ima4 packet of %d bytes is not a whole number of %d-byte groups: %w",
			len(p.Data), stride, io.ErrUnexpectedEOF)
	}
	groups := len(p.Data) / stride
	if groups == 0 {
		return nil
	}
	frames := groups * FramesPerChannelPacket
	if cap(d.backing) < frames*d.channels {
		d.backing = make([]int32, frames*d.channels)
	}
	if d.view == nil {
		d.view = make(audio.Buffer[int32], d.channels)
	}
	for ch := range d.view {
		d.view[ch] = d.backing[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	for g := range groups {
		for ch, plane := range d.view {
			at := g*stride + ch*BytesPerChannelPacket
			if err := aiff.DecodeIMA4Packet(plane[g*FramesPerChannelPacket:(g+1)*FramesPerChannelPacket], p.Data[at:at+BytesPerChannelPacket]); err != nil {
				return err
			}
		}
	}
	return emit(d.view)
}

// NewEncoder implements media.EncodeCodec. The input must be signed 16-bit
// PCM.
func (Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if _, err := pcmFormat(pcm); err != nil {
		return nil, err
	}
	if pcm.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		return nil, fmt.Errorf("%w: ima4 requires signed 16-bit PCM input", audio.ErrFormat)
	}
	channels := len(pcm.Layout)
	e := &encoder{
		format:   pcm.Clone(),
		channels: channels,
		declared: media.NoTime,
		buf:      make([]byte, groupsPerPacket*channels*BytesPerChannelPacket),
		group:    audio.NewBuffer[int32](channels, FramesPerChannelPacket),
	}
	if o.FramesKnown {
		e.declared = o.Frames
	}
	return e, nil
}

type encoder struct {
	format   audio.Format
	channels int
	declared int64

	buf     []byte
	group   audio.Buffer[int32] // The group being filled.
	pending int                 // Frames in group.
	groups  int                 // Whole groups in buf.
	total   int64               // Frames accepted.
	emitted int64               // Frames in emitted packets.
	done    bool
}

func (e *encoder) Stream() media.Stream {
	frames := e.declared
	if e.done {
		frames = e.total
	}
	return media.Stream{Codec: ID, Format: e.format.Clone(), TimeBase: e.format.RateHz, Frames: frames}
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	src, ok := pcm.(audio.Buffer[int32])
	if !ok || src.Channels() != e.channels {
		return fmt.Errorf("%w: ima4 cannot encode a %T block with %d channels", audio.ErrFormat, pcm, pcm.Channels())
	}
	frames := src.Frames()
	for off := 0; off < frames; {
		n := min(frames-off, FramesPerChannelPacket-e.pending)
		for ch, plane := range src {
			copy(e.group[ch][e.pending:], plane[off:off+n])
		}
		e.pending += n
		off += n
		e.total += int64(n)
		if e.pending == FramesPerChannelPacket {
			if err := e.flushGroup(emit, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// flushGroup encodes the current group. A full packet is emitted at once.
func (e *encoder) flushGroup(emit func(media.Packet) error, pad int) error {
	stride := e.channels * BytesPerChannelPacket
	aiff.EncodeIMA4Packets(e.buf[e.groups*stride:(e.groups+1)*stride], e.group)
	e.groups++
	e.pending = 0
	if e.groups == groupsPerPacket || pad != 0 {
		return e.emitPacket(emit, pad)
	}
	return nil
}

func (e *encoder) emitPacket(emit func(media.Packet) error, pad int) error {
	frames := int64(e.groups * FramesPerChannelPacket)
	data := e.buf[:e.groups*e.channels*BytesPerChannelPacket]
	e.groups = 0
	pts := e.emitted
	e.emitted += frames
	return emit(media.Packet{
		Data:     data,
		PTS:      pts,
		Duration: frames,
		End:      media.NoTime,
		TrimEnd:  int64(pad),
		Sync:     true,
		Offset:   -1,
	})
}

func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.done {
		return nil
	}
	e.done = true
	switch {
	case e.pending != 0:
		pad := FramesPerChannelPacket - e.pending
		for _, plane := range e.group {
			clear(plane[e.pending:])
		}
		return e.flushGroup(emit, pad)
	case e.groups != 0:
		return e.emitPacket(emit, 0)
	}
	return nil
}
