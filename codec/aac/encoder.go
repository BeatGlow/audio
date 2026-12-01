package aac

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/mp3"
)

// ADTS writes an AAC-LC stream to a forward-only or seekable destination.
// ADTS does not convey encoder priming or final padding, so decoding yields
// 1024 leading samples plus any padding at the end of the last packet.
type ADTS struct {
	// BitrateKbps limits the raw AAC bitrate before transport headers. Zero
	// uses up to 96 kb/s per channel, subject to the AAC-LC buffer limit.
	BitrateKbps int
}

// MP4 writes AAC-LC as a progressive MP4 (M4A) stream. The destination
// must implement io.WriteSeeker. An edit list records the input sample range.
type MP4 struct {
	// BitrateKbps limits the raw AAC bitrate. Zero uses up to 96 kb/s
	// per channel, subject to the AAC-LC buffer limit.
	BitrateKbps int
}

var (
	_ audio.EncoderSpec           = ADTS{}
	_ audio.EncoderSpec           = MP4{}
	_ audio.EncodeStream[float32] = (*encoder)(nil)
)

const (
	packetFrames = aaclc.SamplesPerFrame
	maxInput     = int64(mp4.MaxPackets-1) * packetFrames // One extra AU drains the overlap.
)

// OpenEncoder opens an ADTS stream accepting mono or stereo Float32 PCM.
func (a ADTS) OpenEncoder(ctx context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, err := newEncoder(cfg, a.BitrateKbps)
	if err != nil {
		return nil, err
	}
	tags, err := mp3.EncodeID3(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if len(tags) > 0 {
		if err := writeAll(w, tags); err != nil {
			return nil, err
		}
	}
	e.adts = w
	return e, nil
}

// OpenEncoder opens a progressive MP4 stream accepting mono or stereo Float32 PCM.
func (m MP4) OpenEncoder(ctx context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, err := newEncoder(cfg, m.BitrateKbps)
	if err != nil {
		return nil, err
	}
	seeker, ok := w.(io.WriteSeeker)
	if !ok {
		return nil, audio.ErrEncodeSeekRequired
	}
	e.metadata, err = mp4.EncodeMetadata(ctx, cfg.Metadata(), cfg.StrictMetadata())
	if err != nil {
		return nil, err
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", audio.ErrEncodeSeekRequired, err)
	}
	e.mp4, err = mp4.StartWriter(seeker, start)
	if err != nil {
		return nil, err
	}
	return e, nil
}

type encoder struct {
	packet        *aaclc.Encoder
	adts          io.Writer
	mp4           *mp4.Writer
	matroska      *matroskastream.Writer
	metadata      []byte
	rate          int
	order         []int
	pending       audio.Buffer[float32]
	buffered      int
	frames        int64
	matroskaFrame int64
}

func newEncoder(cfg audio.EncodeConfig, bitrate int) (*encoder, error) {
	format := cfg.PCMFormat()
	channels := len(format.Layout)
	if format.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		return nil, fmt.Errorf("%w: AAC-LC encoder requires Float32 PCM", audio.ErrFormat)
	}
	order := make([]int, channels)
	switch channels {
	case 1:
		if format.Layout[0] != audio.Mono && format.Layout[0] != audio.FrontCenter {
			return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, format.Layout)
		}
	case 2:
		for i, speaker := range audio.StereoLayout {
			order[i] = slices.Index(format.Layout, speaker)
			if order[i] < 0 {
				return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, format.Layout)
			}
		}
	default:
		return nil, fmt.Errorf("%w: unsupported AAC-LC layout %v", audio.ErrFormat, format.Layout)
	}
	if count, known := cfg.FrameCount(); known && count > maxInput {
		return nil, fmt.Errorf("%w: AAC-LC packet limit exceeded", audio.ErrEncodeFrameCount)
	}
	packet, err := aaclc.NewEncoder(format.RateHz, channels, bitrate)
	if err != nil {
		return nil, err
	}
	pending := audio.BufferPlanes(make(audio.Buffer[float32], channels),
		make([]float32, channels*packetFrames), packetFrames, packetFrames)
	return &encoder{
		packet:  packet,
		rate:    format.RateHz,
		order:   order,
		pending: pending,
	}, nil
}

func (e *encoder) WriteFrames(pcm audio.Buffer[float32]) (int, error) {
	if int64(pcm.Frames()) > maxInput-e.frames {
		return 0, fmt.Errorf("%w: AAC-LC packet limit exceeded", audio.ErrEncodeFrameCount)
	}
	written := 0
	for written < pcm.Frames() {
		count := min(packetFrames-e.buffered, pcm.Frames()-written)
		for ch, input := range e.order {
			for i, sample := range pcm[input][written : written+count] {
				if math.IsNaN(float64(sample)) {
					sample = 0
				}
				e.pending[ch][e.buffered+i] = min(1, max(-1, sample))
			}
		}
		e.buffered += count
		written += count
		e.frames += int64(count)
		if e.buffered == packetFrames {
			if err := e.writePacket(0); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (e *encoder) Finish() error {
	priming := uint32(0)
	if e.frames > 0 || e.matroska != nil {
		priming = packetFrames
		discard := 0
		if e.buffered > 0 {
			discard = packetFrames - e.buffered
			e.pad()
			if err := e.writePacket(0); err != nil {
				return err
			}
		}
		e.pad()
		if err := e.writePacket(discard); err != nil {
			return err
		}
	}
	if e.matroska != nil {
		return e.matroska.Finish()
	}
	if e.mp4 == nil {
		return nil
	}
	return e.mp4.FinishAAC(mp4.AACDescription{
		Rate:               uint32(e.rate),
		Channels:           uint16(len(e.order)),
		Config:             e.packet.Config(),
		FramesPerPacket:    packetFrames,
		Priming:            priming,
		PresentationFrames: uint64(e.frames),
	}, e.metadata)
}

func (e *encoder) Release() error {
	*e = encoder{}
	return nil
}

func (e *encoder) pad() {
	for _, plane := range e.pending {
		clear(plane[e.buffered:])
	}
}

func (e *encoder) writePacket(discardFrames int) error {
	packet := e.packet.Encode(e.pending)
	e.buffered = 0
	if e.mp4 != nil {
		return e.mp4.WritePacket(packet)
	}
	if e.matroska != nil {
		return e.writeMatroskaPacket(packet, discardFrames)
	}
	header, err := adts.Build(adts.Header{
		Profile:                1,
		SamplingFrequencyIndex: uint8(e.packet.SampleRateIndex()),
		ChannelConfiguration:   uint8(len(e.order)),
		FrameLength:            len(packet) + adts.HeaderSize,
		BufferFullness:         adts.VariableBitRateBufferFullness,
	})
	if err != nil {
		return err
	}
	if err := writeAll(e.adts, header); err != nil {
		return err
	}
	return writeAll(e.adts, packet)
}

func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}
