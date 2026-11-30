package alac

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

// MP4 writes a progressive MP4 (M4A) file containing Apple Lossless audio.
// The destination must implement io.WriteSeeker. Input is signed 16-, 20-,
// 24- or 32-bit PCM in one of the standard ALAC layouts, up to eight channels.
type MP4 struct{}

// OpenEncoder opens an ALAC stream with 4096-frame packets.
func (MP4) OpenEncoder(ctx context.Context, out io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	pcm := cfg.PCMFormat()
	depth, channels := pcm.Encoding.Bits, len(pcm.Layout)
	if pcm.Encoding.Kind != audio.SignedPCM || !alac.ValidDepth(depth) ||
		channels < 1 || channels > 8 || uint64(pcm.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: ALAC requires 16-, 20-, 24- or 32-bit signed PCM", audio.ErrFormat)
	}
	order, err := alacPlaneOrder(pcm.Layout)
	if err != nil {
		return nil, err
	}
	if frames, known := cfg.FrameCount(); known && frames > int64(mp4.MaxPackets)*alac.FramesPerPacket {
		return nil, fmt.Errorf("%w: ALAC packet limit exceeded", audio.ErrEncodeFrameCount)
	}
	writer, ok := out.(io.WriteSeeker)
	if !ok {
		return nil, audio.ErrEncodeSeekRequired
	}
	metadata, err := mp4.EncodeMetadata(ctx, cfg.Metadata(), cfg.StrictMetadata())
	if err != nil {
		return nil, err
	}

	start, err := writer.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrEncodeSeekRequired, err)
	}
	container, err := mp4.StartWriter(writer, start)
	if err != nil {
		return nil, err
	}
	pending := make(audio.Buffer[int32], channels)
	for ch := range pending {
		pending[ch] = make([]int32, alac.FramesPerPacket)
	}
	return &mp4Encoder{
		container: container,
		depth:     depth,
		rate:      uint32(pcm.RateHz),
		order:     order,
		pending:   pending,
		metadata:  metadata,
	}, nil
}

func alacPlaneOrder(layout audio.Layout) ([]int, error) {
	canonical := alac.PCMLayout(len(layout))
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

type mp4Encoder struct {
	container *mp4.Writer
	metadata  []byte
	depth     int
	rate      uint32
	order     []int
	pending   audio.Buffer[int32]
	buffered  int
	packet    alac.PacketEncoder
}

func (e *mp4Encoder) WriteFrames(pcm audio.Buffer[int32]) (int, error) {
	written := 0
	for written < pcm.Frames() {
		if e.container.Packets() == mp4.MaxPackets {
			return written, fmt.Errorf("%w: ALAC packet limit exceeded", audio.ErrEncodeFrameCount)
		}
		count := min(alac.FramesPerPacket-e.buffered, pcm.Frames()-written)
		for ch, input := range e.order {
			copy(e.pending[ch][e.buffered:], pcm[input][written:written+count])
		}
		e.buffered += count
		written += count
		if e.buffered == alac.FramesPerPacket {
			if err := e.flushPacket(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (e *mp4Encoder) flushPacket() error {
	var planes [8][]int32
	for ch := range e.pending {
		planes[ch] = e.pending[ch][:e.buffered]
	}
	packet := e.packet.Encode(planes[:len(e.pending)], e.depth)
	if err := e.container.WritePacket(packet); err != nil {
		return err
	}
	e.buffered = 0
	return nil
}

func (e *mp4Encoder) Finish() error {
	tail := e.buffered
	if tail != 0 {
		if err := e.flushPacket(); err != nil {
			return err
		}
	}
	channels := len(e.order)
	description := mp4.AudioDescription{
		Rate:            e.rate,
		Channels:        uint16(channels),
		Depth:           uint16(e.depth),
		Cookie:          alac.MagicCookie(e.depth, channels, int(e.rate), e.container.LargestPacket()),
		FramesPerPacket: alac.FramesPerPacket,
		FinalFrames:     uint32(tail),
	}
	if channels > 2 {
		description.LayoutTag = alac.ChannelLayoutTag(channels)
	}
	return e.container.Finish(description, e.metadata)
}

func (e *mp4Encoder) Release() error {
	*e = mp4Encoder{}
	return nil
}
