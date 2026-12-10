package aac

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/media"
)

// maxInput is the longest input the encoder takes, as before. One extra
// access unit drains the overlap.
const maxInput = int64(m4a.MaxPackets-1) * FramesPerPacket

// NewEncoder implements media.EncodeCodec. The input is Float32 PCM with a
// mono layout or a stereo layout of any plane order.
//
// Packets last 1024 ticks of the sampling rate. The first carries 1024
// priming samples, which Stream.PreSkip records, and the last carries the
// padding, which its TrimEnd records. After Flush, Stream.Frames is the
// number of input frames.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	channels := len(pcm.Layout)
	if pcm.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		return nil, fmt.Errorf("%w: AAC-LC encoder requires Float32 PCM", audio.ErrFormat)
	}
	order := make([]int, channels)
	switch channels {
	case 1:
		if pcm.Layout[0] != audio.Mono && pcm.Layout[0] != audio.FrontCenter {
			return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, pcm.Layout)
		}
	case 2:
		for i, speaker := range audio.StereoLayout {
			order[i] = slices.Index(pcm.Layout, speaker)
			if order[i] < 0 {
				return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, pcm.Layout)
			}
		}
	default:
		return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, pcm.Layout)
	}
	if o.FramesKnown && o.Frames > maxInput {
		return nil, errFrameCount()
	}
	packet, err := aaclc.NewEncoder(pcm.RateHz, channels, c.BitrateKbps)
	if err != nil {
		return nil, err
	}
	layout := pcm.Layout
	if channels == 2 {
		layout = audio.StereoLayout
	}
	e := &encoder{
		packet:  packet,
		order:   order,
		pending: audio.NewBuffer[float32](channels, FramesPerPacket),
	}
	e.stream = media.Stream{
		Codec:  ID,
		Config: packet.Config(),
		Format: audio.Format{
			RateHz:   pcm.RateHz,
			Layout:   slices.Clone(layout),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
		TimeBase: pcm.RateHz,
		PreSkip:  FramesPerPacket,
		Frames:   media.NoTime,
	}
	return e, nil
}

func errFrameCount() error {
	return fmt.Errorf("%w: AAC-LC packet limit exceeded", media.ErrFrameCount)
}

type encoder struct {
	packet   *aaclc.Encoder
	stream   media.Stream
	order    []int // Input plane of each stream channel.
	pending  audio.Buffer[float32]
	buffered int
	frames   int64 // Input frames accepted.
	packets  int64 // Packets emitted.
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
		return fmt.Errorf("media: aac: encode after flush")
	}
	in, ok := pcm.(audio.Buffer[float32])
	if !ok || len(in) != len(e.order) {
		return fmt.Errorf("%w: AAC-LC encoder takes %d planes of float32", audio.ErrFormat, len(e.order))
	}
	if int64(in.Frames()) > maxInput-e.frames {
		return errFrameCount()
	}
	for written := 0; written < in.Frames(); {
		count := min(FramesPerPacket-e.buffered, in.Frames()-written)
		for ch, plane := range e.order {
			dst := e.pending[ch][e.buffered : e.buffered+count]
			for i, sample := range in[plane][written : written+count] {
				if math.IsNaN(float64(sample)) {
					sample = 0
				}
				dst[i] = min(1, max(-1, sample))
			}
		}
		e.buffered += count
		written += count
		e.frames += int64(count)
		if e.buffered == FramesPerPacket {
			if err := e.emit(0, emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush encodes the partial packet and one more of silence, which drains the
// overlap. The last packet trims the padding.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	e.flushed = true
	if e.frames > 0 {
		discard := 0
		if e.buffered > 0 {
			discard = FramesPerPacket - e.buffered
			e.pad()
			if err := e.emit(0, emit); err != nil {
				return err
			}
		}
		e.pad()
		if err := e.emit(discard, emit); err != nil {
			return err
		}
	}
	e.stream.Frames = e.frames
	return nil
}

func (e *encoder) pad() {
	for _, plane := range e.pending {
		clear(plane[e.buffered:])
	}
}

func (e *encoder) emit(discard int, emit func(media.Packet) error) error {
	data := e.packet.Encode(e.pending)
	e.buffered = 0
	p := media.Packet{
		Data:     data,
		PTS:      e.packets * FramesPerPacket,
		Duration: FramesPerPacket,
		End:      media.NoTime,
		TrimEnd:  int64(discard),
		Sync:     true,
		Offset:   -1,
	}
	e.packets++
	return emit(p)
}
