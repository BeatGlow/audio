package opus

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/multistream"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	granuleRate    = 48000
	maxChannels    = 8
	maxPacketBytes = maxChannels * (1276 + 2) // TOC, payload, and self-delimiting length.
)

// Ogg encodes Float32 PCM as Ogg Opus using gopus. It accepts the five Opus
// input rates and speaker layouts corresponding to mapping families 0 and 1.
// Input planes may be in any order. Metadata supports Vorbis comments.
type Ogg struct{}

// Matroska encodes Float32 PCM as Opus in a single audio track. It accepts
// the same PCM rates and layouts as [Ogg].
type Matroska struct {
	// WebM selects the WebM document profile.
	WebM bool
}

var (
	_ audio.EncoderSpec           = Ogg{}
	_ audio.EncoderSpec           = Matroska{}
	_ audio.EncodeStream[float32] = (*encoder)(nil)
)

// OpenEncoder implements audio.EncoderSpec.
func (m Matroska) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, head, err := openEncoder(ctx, config)
	if err != nil {
		return nil, err
	}
	delay, _ := audio.TimeAtFrame(int64(e.delay)*e.scale, granuleRate)
	frames, known := config.FrameCount()
	if known {
		coded := frames*e.scale + int64(e.delay)*e.scale
		packetSamples := int64(e.frameSize) * e.scale
		maxSamples, _ := audio.FrameAt(time.Duration(math.MaxInt64), granuleRate)
		if (coded-1)/packetSamples >= maxSamples/packetSamples {
			return nil, audio.ErrEncodeFrameCount
		}
	}
	e.matroska, err = matroskastream.NewWriter(w, matroskastream.Track{
		CodecID:      "A_OPUS",
		CodecPrivate: head,
		SampleRate:   granuleRate / int(e.scale),
		Channels:     e.channels,
		CodecDelay:   delay,
		SeekPreRoll:  80 * time.Millisecond,
	}, matroskastream.WriteOptions{
		WebM: m.WebM, Metadata: config.Metadata(), StrictMetadata: config.StrictMetadata(),
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

// OpenEncoder implements audio.EncoderSpec.
func (Ogg) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, head, err := openEncoder(ctx, config)
	if err != nil {
		return nil, err
	}
	if config.StrictMetadata() && len(config.Metadata().Artwork()) != 0 {
		return nil, fmt.Errorf("%w: Opus artwork", audio.ErrUnsupportedEncodeOption)
	}
	comments, err := tagdata.BuildVorbisComments(config.Metadata(), tagdata.VorbisCommentOptions{
		Strict:   config.StrictMetadata(),
		Reserved: []tagdata.ReservedVorbisField{{Name: "METADATA_BLOCK_PICTURE"}},
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.out = ogg.NewWriter(w)
	tags := make([]byte, 0, len("OpusTags")+comments.Size)
	tags = comments.AppendTo(append(tags, "OpusTags"...))
	if err := e.writeHeaders(head, tags); err != nil {
		_ = e.Release()
		return nil, err
	}
	return e, nil
}

func openEncoder(ctx context.Context, config audio.EncodeConfig) (*encoder, []byte, error) {
	pcm := config.PCMFormat()
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, nil, fmt.Errorf("%w: Opus encoder requires Float32 PCM", audio.ErrFormat)
	}
	switch pcm.RateHz {
	case 8000, 12000, 16000, 24000, 48000:
	default:
		return nil, nil, fmt.Errorf("%w: unsupported Opus input sample rate %d", audio.ErrFormat, pcm.RateHz)
	}
	channels := len(pcm.Layout)
	if channels < 1 || channels > maxChannels {
		return nil, nil, fmt.Errorf("%w: Opus encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	order := make([]int, channels)
	for i, speaker := range opus.SurroundLayout(channels) {
		order[i] = slices.Index(pcm.Layout, speaker)
		if order[i] < 0 {
			return nil, nil, fmt.Errorf("%w: unsupported Opus speaker layout %v", audio.ErrFormat, pcm.Layout)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	frames, _ := config.FrameCount()
	return newEncoder(pcm.RateHz, order, frames)
}

type encoder struct {
	codec     *gopus.MultistreamEncoder
	out       *ogg.Writer
	matroska  *matroskastream.Writer
	pcm       []float32
	order     []int
	packet    [maxPacketBytes]byte
	channels  int
	frameSize int
	pending   int
	delay     int
	scale     int64
	coded     int64 // Decoded duration of complete packets on the 48 kHz clock.
}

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
	scale := int64(granuleRate / rate)
	preSkip := int64(delay) * scale
	if preSkip <= 0 || preSkip > math.MaxUint16 {
		return nil, nil, fmt.Errorf("opus: encoder lookahead %d is out of the OpusHead range", delay)
	}
	if frames > (math.MaxInt64-preSkip)/scale {
		return nil, nil, fmt.Errorf("%w: Opus granule position exceeds 63 bits", audio.ErrEncodeFrameCount)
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

func (e *encoder) WriteFrames(src audio.Buffer[float32]) (int, error) {
	frames := src.Frames()
	if int64(frames) > (math.MaxInt64-e.coded)/e.scale-int64(e.pending+e.delay) {
		return 0, fmt.Errorf("%w: Opus granule position exceeds 63 bits", audio.ErrEncodeFrameCount)
	}
	written := 0
	for written < frames {
		count := min(frames-written, e.frameSize-e.pending)
		for ch, input := range e.order {
			dst := e.pcm[e.pending*e.channels+ch:]
			for i, sample := range src[input][written : written+count] {
				dst[i*e.channels] = sample
			}
		}
		e.pending += count
		if e.pending == e.frameSize {
			if err := e.writeFullPacket(); err != nil {
				return written, err
			}
		}
		written += count
	}
	return written, nil
}

func (e *encoder) Finish() error {
	// Pad the pending input with silence to recover the samples held by the
	// encoder. The EOS granule discards excess padding.
	remaining := e.pending + e.delay
	final := e.coded + int64(remaining)*e.scale
	clear(e.pcm[e.pending*e.channels:])
	for remaining > e.frameSize {
		if err := e.writeFullPacket(); err != nil {
			return err
		}
		remaining -= e.frameSize
		clear(e.pcm)
	}
	if err := e.writePacket(final); err != nil {
		return err
	}
	if e.matroska != nil {
		return e.matroska.Finish()
	}
	return e.out.Finish()
}

func (e *encoder) Release() error {
	*e = encoder{}
	return nil
}

func (e *encoder) writeHeaders(head, tags []byte) error {
	if err := e.out.WritePacket(head, 0); err != nil {
		return err
	}
	if err := e.out.WritePacket(tags, 0); err != nil {
		return err
	}
	return e.out.Flush()
}

func (e *encoder) writeFullPacket() error {
	end := e.coded + int64(e.frameSize)*e.scale
	if err := e.writePacket(end); err != nil {
		return err
	}
	e.coded = end
	return nil
}

func (e *encoder) writePacket(granule int64) error {
	n, err := e.codec.Encode(e.pcm, e.packet[:])
	if err != nil {
		return fmt.Errorf("opus: encode packet: %w", err)
	}
	if n <= 0 || n > len(e.packet) {
		return fmt.Errorf("opus: encoder returned invalid packet size %d", n)
	}
	e.pending = 0
	if e.matroska == nil {
		return e.out.WritePacket(e.packet[:n], granule)
	}
	endSample := e.coded + int64(e.frameSize)*e.scale
	start, _ := audio.TimeAtFrame(e.coded, granuleRate)
	end, ok := audio.TimeAtFrame(endSample, granuleRate)
	if !ok {
		return audio.ErrEncodeFrameCount
	}
	presentedEnd, _ := audio.TimeAtFrame(granule, granuleRate)
	return e.matroska.WritePacket(matroskastream.AudioPacket{
		Data: e.packet[:n], Timestamp: start, Duration: end - start,
		DiscardPadding: end - presentedEnd,
	})
}
