package alac

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/media"
)

// maxFrames is the longest input the encoder takes. The container indexes at
// most m4a.MaxPackets packets.
const maxFrames = int64(m4a.MaxPackets) * FramesPerPacket

// NewEncoder implements media.EncodeCodec. The input is signed 16-, 20-, 24-
// or 32-bit PCM with up to eight channels in one of the ALAC layouts.
func (Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	depth, channels := pcm.Encoding.Bits, len(pcm.Layout)
	if pcm.Encoding.Kind != audio.SignedPCM || !core.ValidDepth(depth) ||
		channels < 1 || channels > 8 || pcm.RateHz < 1 || uint64(pcm.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: ALAC requires 16-, 20-, 24- or 32-bit signed PCM", audio.ErrFormat)
	}
	order, err := planeOrder(pcm.Layout)
	if err != nil {
		return nil, err
	}
	if o.FramesKnown && o.Frames > maxFrames {
		return nil, fmt.Errorf("%w: ALAC packet limit exceeded", media.ErrFrameCount)
	}
	pending := audio.NewBuffer[int32](channels, FramesPerPacket)
	e := &encoder{depth: depth, rate: pcm.RateHz, order: order, pending: pending}
	e.stream = media.Stream{
		Codec:  ID,
		Config: core.MagicCookie(depth, channels, pcm.RateHz, 0),
		Format: audio.Format{
			RateHz:   pcm.RateHz,
			Layout:   core.PCMLayout(channels),
			Encoding: pcm.Encoding,
		},
		TimeBase: pcm.RateHz,
		Frames:   media.NoTime,
	}
	return e, nil
}

// planeOrder gives, for each plane of the ALAC layout, the input plane that
// holds it.
func planeOrder(layout audio.Layout) ([]int, error) {
	canonical := core.PCMLayout(len(layout))
	order := make([]int, len(layout))
	for i, channel := range canonical {
		at := slices.Index(layout, channel)
		if channel == audio.Mono && layout[0] == audio.FrontCenter {
			at = 0
		}
		if at < 0 {
			return nil, fmt.Errorf("%w: ALAC requires channel layout %v, got %v", audio.ErrFormat, canonical, layout)
		}
		order[i] = at
	}
	return order, nil
}

type encoder struct {
	stream   media.Stream
	depth    int
	rate     int
	order    []int
	pending  audio.Buffer[int32]
	buffered int
	frames   int64
	packets  int
	largest  uint32
	packet   core.PacketEncoder
	flushed  bool
}

var _ media.PacketEncoder = (*encoder)(nil)

func (e *encoder) Stream() media.Stream {
	s := e.stream
	s.Config = slices.Clone(s.Config)
	s.Format = s.Format.Clone()
	return s
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.flushed {
		return fmt.Errorf("media: alac: encode after flush")
	}
	in, ok := pcm.(audio.Buffer[int32])
	if !ok || len(in) != len(e.order) {
		return fmt.Errorf("%w: ALAC encoder takes %d planes of int32", audio.ErrFormat, len(e.order))
	}
	if int64(in.Frames()) > maxFrames-e.frames {
		return fmt.Errorf("%w: ALAC packet limit exceeded", media.ErrFrameCount)
	}
	for written := 0; written < in.Frames(); {
		count := min(FramesPerPacket-e.buffered, in.Frames()-written)
		for ch, input := range e.order {
			copy(e.pending[ch][e.buffered:], in[input][written:written+count])
		}
		e.buffered += count
		written += count
		if e.buffered == FramesPerPacket {
			if err := e.emit(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush encodes the short last packet, if any, and finalizes the stream.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	e.flushed = true
	if e.buffered != 0 {
		if err := e.emit(emit); err != nil {
			return err
		}
	}
	e.stream.Config = core.MagicCookie(e.depth, len(e.order), e.rate, e.largest)
	e.stream.Frames = e.frames
	return nil
}

func (e *encoder) emit(emit func(media.Packet) error) error {
	var planes [8][]int32
	for ch := range e.pending {
		planes[ch] = e.pending[ch][:e.buffered]
	}
	data := e.packet.Encode(planes[:len(e.pending)], e.depth)
	n := int64(e.buffered)
	p := media.Packet{
		Data:     data,
		PTS:      e.frames,
		Duration: n,
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	e.frames += n
	e.buffered = 0
	e.packets++
	e.largest = max(e.largest, uint32(len(data)))
	return emit(p)
}
