package vorbis

import (
	"context"
	"encoding/binary"
	"fmt"

	lys "github.com/stubbedev/lys-lib/media/vorbis"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// NewDecoder implements media.DecodeCodec. Stream.Config must hold the three
// header packets in Xiph lacing.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	headers, err := Headers(s.Config)
	if err != nil {
		return nil, fmt.Errorf("media: vorbis: %w", err)
	}
	id := headers[0]
	// The identification header: type, "vorbis", version 0, channels, rate,
	// three bit rates, block sizes and the framing bit.
	if len(id) != 30 || string(id[:7]) != "\x01vorbis" || binary.LittleEndian.Uint32(id[7:11]) != 0 ||
		id[11] == 0 || id[29]&1 == 0 {
		return nil, fmt.Errorf("media: vorbis: %w: invalid identification header", media.ErrUnsupported)
	}
	short, long := id[28]&15, id[28]>>4
	if short < 6 || long > 13 || short > long || binary.LittleEndian.Uint32(id[12:16]) > 1_048_575 {
		return nil, fmt.Errorf("media: vorbis: %w: invalid identification header", media.ErrUnsupported)
	}
	dec, err := lys.NewDecoder(headers[0], headers[1], headers[2])
	if err != nil {
		return nil, fmt.Errorf("media: vorbis: %w", err)
	}
	return &decoder{
		ctx: ctx, dec: dec, preRoll: 1 << long,
		format: audio.Format{
			RateHz:   dec.SampleRate(),
			Layout:   Layout(dec.Channels()),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		},
	}, nil
}

type decoder struct {
	ctx     context.Context
	dec     *lys.Decoder
	format  audio.Format
	preRoll int64
	samples []int16
	planes  audio.Buffer[int32]
	block   audio.Block // The planes, boxed once.
}

var _ media.PreRoller = (*decoder)(nil)

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller: one long block, so the overlap of the
// packet before the target is primed and decoded.
func (d *decoder) PreRoll() int64 { return d.preRoll }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset forgets the overlap with the packet before.
func (d *decoder) Reset() error {
	d.dec.Reset()
	return nil
}

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	samples, err := d.dec.Decode(d.samples[:0], p.Data)
	if err != nil {
		return fmt.Errorf("media: %w", err)
	}
	d.samples = samples
	if len(samples) == 0 {
		return nil
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	channels := len(d.format.Layout)
	frames := len(samples) / channels
	if d.planes == nil {
		d.planes = make(audio.Buffer[int32], channels)
		d.block = d.planes
	}
	for ch := range d.planes {
		if cap(d.planes[ch]) < frames {
			d.planes[ch] = make([]int32, frames)
		} else {
			d.planes[ch] = d.planes[ch][:frames]
		}
		plane := d.planes[ch]
		for i := range plane {
			plane[i] = int32(samples[i*channels+ch])
		}
	}
	return emit(d.block)
}
