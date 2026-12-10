package opus

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/multistream"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
)

const (
	maxChannels    = 8
	maxPacketBytes = maxChannels * (1276 + 2) // TOC, payload, and self-delimiting length.
)

// NewEncoder implements media.EncodeCodec.
func (Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, fmt.Errorf("%w: Opus encoder requires Float32 PCM", audio.ErrFormat)
	}
	switch pcm.RateHz {
	case 8000, 12000, 16000, 24000, 48000:
	default:
		return nil, fmt.Errorf("%w: unsupported Opus input sample rate %d", audio.ErrFormat, pcm.RateHz)
	}
	channels := len(pcm.Layout)
	if channels < 1 || channels > maxChannels {
		return nil, fmt.Errorf("%w: Opus encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	layout := xiph.VorbisLayout(channels)
	order := make([]int, channels)
	for i, speaker := range layout {
		order[i] = slices.Index(pcm.Layout, speaker)
		if order[i] < 0 {
			return nil, fmt.Errorf("%w: unsupported Opus speaker layout %v", audio.ErrFormat, pcm.Layout)
		}
	}
	var frames int64
	if o.FramesKnown {
		frames = o.Frames
	}
	e, head, err := newEncoder(pcm.RateHz, order, frames)
	if err != nil {
		return nil, err
	}
	e.stream = media.Stream{
		Codec:  ID,
		Config: head,
		Format: audio.Format{
			RateHz: RateHz, Layout: slices.Clone(layout),
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		},
		TimeBase: RateHz,
		PreSkip:  int64(e.delay) * e.scale,
		Frames:   media.NoTime,
		Metadata: o.Metadata,
	}
	return e, nil
}

func errFrameCount() error {
	return fmt.Errorf("%w: Opus granule position exceeds 63 bits", media.ErrFrameCount)
}

type encoder struct {
	codec     *gopus.MultistreamEncoder
	stream    media.Stream
	pcm       []float32
	order     []int
	packet    [maxPacketBytes]byte
	channels  int
	frameSize int
	pending   int
	delay     int
	scale     int64
	coded     int64 // Decoded duration of complete packets on the 48 kHz clock.
	input     int64 // Input frames accepted.
	flushed   bool
}

var _ media.PacketEncoder = (*encoder)(nil)

func newEncoder(rate int, order []int, frames int64) (*encoder, []byte, error) {
	channels := len(order)
	streams, coupled, mapping, err := multistream.DefaultMapping(channels)
	if err != nil {
		return nil, nil, fmt.Errorf("opus: select channel mapping: %w", err)
	}
	packetEncoder, err := gopus.NewMultistreamEncoder(
		rate, channels, streams, coupled, mapping, gopus.ApplicationAudio,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("opus: create encoder: %w", err)
	}
	// Match libopus's automatic bitrate selection for the input rate and layout.
	if err := packetEncoder.SetBitrate(gopus.BitrateAuto); err != nil {
		return nil, nil, fmt.Errorf("opus: set automatic bitrate: %w", err)
	}
	delay := packetEncoder.Lookahead()
	scale := int64(RateHz / rate)
	preSkip := int64(delay) * scale
	if preSkip <= 0 || preSkip > math.MaxUint16 {
		return nil, nil, fmt.Errorf("opus: encoder lookahead %d is out of the OpusHead range", delay)
	}
	if frames > (math.MaxInt64-preSkip)/scale {
		return nil, nil, errFrameCount()
	}
	family := byte(0)
	if channels > 2 {
		family = 1
	}
	head := append([]byte("OpusHead"), 1, byte(channels))
	head = binary.LittleEndian.AppendUint16(head, uint16(preSkip))
	head = binary.LittleEndian.AppendUint32(head, uint32(rate))
	head = append(head, 0, 0, family) // zero output gain
	if family != 0 {
		head = append(head, byte(streams), byte(coupled))
		head = append(head, mapping...)
	}
	frameSize := packetEncoder.FrameSize()
	return &encoder{
		codec: packetEncoder, channels: channels, order: order, frameSize: frameSize,
		pcm: make([]float32, frameSize*channels), scale: scale, delay: delay,
	}, head, nil
}

func (e *encoder) Stream() media.Stream {
	s := e.stream
	s.Config = slices.Clone(s.Config)
	s.Format = s.Format.Clone()
	return s
}

func (e *encoder) Close() error { return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.flushed {
		return fmt.Errorf("media: opus: encode after flush")
	}
	src, ok := pcm.(audio.Buffer[float32])
	if !ok || len(src) != e.channels {
		return fmt.Errorf("%w: Opus encoder takes %d planes of float32", audio.ErrFormat, e.channels)
	}
	frames := src.Frames()
	if int64(frames) > (math.MaxInt64-e.coded)/e.scale-int64(e.pending+e.delay) {
		return errFrameCount()
	}
	for written := 0; written < frames; {
		count := min(frames-written, e.frameSize-e.pending)
		for ch, input := range e.order {
			dst := e.pcm[e.pending*e.channels+ch:]
			for i, sample := range src[input][written : written+count] {
				dst[i*e.channels] = sample
			}
		}
		e.pending += count
		e.input += int64(count)
		written += count
		if e.pending == e.frameSize {
			if err := e.writeFullPacket(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush pads the pending input with silence to recover the samples the
// encoder holds. The last packet's trim discards the excess padding.
func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.flushed {
		return nil
	}
	e.flushed = true
	remaining := e.pending + e.delay
	final := e.coded + int64(remaining)*e.scale
	clear(e.pcm[e.pending*e.channels:])
	for remaining > e.frameSize {
		if err := e.writeFullPacket(emit); err != nil {
			return err
		}
		remaining -= e.frameSize
		clear(e.pcm)
	}
	if err := e.writePacket(final, emit); err != nil {
		return err
	}
	e.stream.Frames = e.input * e.scale
	return nil
}

func (e *encoder) writeFullPacket(emit func(media.Packet) error) error {
	end := e.coded + int64(e.frameSize)*e.scale
	if err := e.writePacket(end, emit); err != nil {
		return err
	}
	e.coded = end
	return nil
}

func (e *encoder) writePacket(granule int64, emit func(media.Packet) error) error {
	n, err := e.codec.Encode(e.pcm, e.packet[:])
	if err != nil {
		return fmt.Errorf("opus: encode packet: %w", err)
	}
	if n <= 0 || n > len(e.packet) {
		return fmt.Errorf("opus: encoder returned invalid packet size %d", n)
	}
	e.pending = 0
	duration := int64(e.frameSize) * e.scale
	return emit(media.Packet{
		Data:     e.packet[:n],
		PTS:      e.coded,
		Duration: duration,
		End:      granule,
		TrimEnd:  e.coded + duration - granule,
		Sync:     true,
		Offset:   -1,
	})
}
