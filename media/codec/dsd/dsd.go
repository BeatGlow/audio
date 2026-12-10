package dsd

import (
	"context"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID of packed DSD, and DSTID the ID of DST frames.
const (
	ID    media.CodecID = "dsd"
	DSTID media.CodecID = "dst"
)

// Multiples that Codec.Multiple accepts when encoding.
const (
	DSD64   = 64
	DSD128  = 128
	DSD256  = 256
	DSD512  = 512
	DSD1024 = 1024
)

// Codec decodes packed DSD to PCM and encodes PCM as DSD.
type Codec struct {
	// Multiple is the DSD multiple of 44.1 or 48 kHz that NewEncoder produces:
	// 64, 128, 256, 512 or 1024. Decoding ignores it, and a zero Multiple has no
	// encoder.
	Multiple int

	// PCMRateHz is the rate of the decoder's PCM. Zero selects 88.2 or 96 kHz
	// by the family of the one-bit rate.
	PCMRateHz int
}

// DST decodes DST frames to PCM.
type DST struct {
	// PCMRateHz is the rate of the decoder's PCM, as for Codec.
	PCMRateHz int
}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
	_ media.DecodeCodec = DST{}
	_ media.RateDecoder = Codec{}
	_ media.RateDecoder = DST{}
	_ media.DSDExpander = DST{}
)

func init() {
	media.RegisterCodec(Codec{})
	media.RegisterCodec(DST{})
}

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// ID implements media.Codec.
func (DST) ID() media.CodecID { return DSTID }

func errorf(format string, args ...any) error { return fmt.Errorf("dsd: "+format, args...) }

// NewDecoder implements media.DecodeCodec.
func (c Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	return newDecoder(ctx, s, c.PCMRateHz, false)
}

// NewDecoder implements media.DecodeCodec.
func (c DST) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	return newDecoder(ctx, s, c.PCMRateHz, true)
}

// NewDecoderAt implements media.RateDecoder: it filters straight to rateHz.
func (Codec) NewDecoderAt(ctx context.Context, s media.Stream, rateHz int) (media.PacketDecoder, error) {
	return newDecoder(ctx, s, rateHz, false)
}

// NewDecoderAt implements media.RateDecoder: it filters straight to rateHz.
func (DST) NewDecoderAt(ctx context.Context, s media.Stream, rateHz int) (media.PacketDecoder, error) {
	return newDecoder(ctx, s, rateHz, true)
}

// ExpandDSD implements media.DSDExpander. An empty packet is silence.
func (DST) ExpandDSD(dst []byte, s media.Stream, p media.Packet) ([]byte, error) {
	if s.DSD == nil {
		return nil, errorf("%w: the stream is not DSD", audio.ErrFormat)
	}
	data, err := expandFrame(p.Data, len(s.DSD.Layout))
	if err != nil {
		return nil, err
	}
	return append(dst, data...), nil
}

func newDecoder(ctx context.Context, s media.Stream, pcmRate int, compressed bool) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.DSD == nil {
		return nil, errorf("%w: the stream is not DSD", audio.ErrFormat)
	}
	if len(s.Config) != 0 {
		return nil, errorf("%w: the configuration must be empty", audio.ErrFormat)
	}
	f, err := dsd.NewFilter(*s.DSD, pcmRate)
	if err != nil {
		return nil, errorf("%w", err)
	}
	return &decoder{ctx: ctx, f: f, channels: len(s.DSD.Layout), rate: s.DSD.RateHz, compressed: compressed, sync: true}, nil
}

type decoder struct {
	ctx        context.Context
	f          *dsd.Filter
	channels   int
	rate       int
	compressed bool
	sync       bool // The next packet starts at a new position.
	emit       func(audio.Block) error
	write      func(audio.Block) error
}

func (d *decoder) PCMFormat() audio.Format { return d.f.PCMFormat() }

// PreRoll implements media.PreRoller.
func (d *decoder) PreRoll() int64 {
	if d.compressed {
		// A seek lands on a frame start, so round up to whole frames.
		const frame = 2822400 / 75
		return (d.f.PreRoll()*int64(d.rate)/2822400 + frame - 1) / frame * frame
	}
	return d.f.PreRoll()
}

func (d *decoder) Reset() error {
	d.f.Reset()
	d.sync = true
	return nil
}

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	data := p.Data
	if d.compressed {
		var err error
		if data, err = expandFrame(p.Data, d.channels); err != nil {
			return err
		}
	}
	if d.sync {
		d.sync = false
		if p.PTS != media.NoTime && p.PTS > 0 {
			if p.PTS%8 != 0 {
				return errorf("%w: packet starts inside a byte", audio.ErrFormat)
			}
			if err := d.f.SeekTo(d.frameAt(p.PTS), p.PTS/8); err != nil {
				return errorf("%w", err)
			}
		}
	}
	if d.emit == nil {
		d.write = func(b audio.Block) error { return d.emit(b) }
	}
	d.emit = emit
	if err := d.f.Write(data, d.write); err != nil {
		return errorf("%w", err)
	}
	return nil
}

// frameAt converts ticks to PCM frames the way the reader does: to the
// nearest frame.
func (d *decoder) frameAt(ticks int64) int64 {
	frame, ok := audio.Rescale(ticks, uint64(d.f.PCMFormat().RateHz), uint64(d.rate), audio.RoundNearest)
	if !ok {
		return math.MaxInt64
	}
	return frame
}

// silenceByte is the DSD pattern for silence, which a missing DST frame
// stands for.
const silenceByte = 0x69

// expandFrame turns one DST frame into packed bytes. An empty frame, which a
// disc leaves where it has none, is silence.
func expandFrame(frame []byte, channels int) ([]byte, error) {
	if len(frame) == 0 {
		out := make([]byte, channels*dsd.DSTFrameBytes)
		for i := range out {
			out[i] = silenceByte
		}
		return out, nil
	}
	data, err := dsd.DecodeDSTFrame(frame, channels)
	if err != nil {
		return nil, errorf("decode DST frame: %w", err)
	}
	return data, nil
}
