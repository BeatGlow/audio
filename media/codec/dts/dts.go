package dts

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "dts"

// PreRoll is the pre-roll of the decoder, in ticks. It covers the longest
// Core frame and the history the lossless extension keeps from the Core.
const PreRoll = 8192

// Codec decodes DTS. The zero value is registered.
type Codec struct{}

var _ media.DecodeCodec = Codec{}

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// FormatOf returns the output format of a stream from its first packet.
func FormatOf(first []byte) (audio.Format, error) {
	d, err := dts.NewDecoder(first)
	if err != nil {
		return audio.Format{}, classify(err)
	}
	return d.PCMFormat(), nil
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("media: dts: %w", err)
	if errors.Is(err, dts.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.Config) != 0 {
		return nil, fmt.Errorf("media: dts: %w: the configuration must be empty", media.ErrUnsupported)
	}
	if s.Format.RateHz <= 0 || len(s.Format.Layout) == 0 {
		return nil, fmt.Errorf("media: dts: %w: the stream needs a rate and a channel layout", audio.ErrFormat)
	}
	return &decoder{ctx: ctx, format: audio.Format{
		RateHz:   s.Format.RateHz,
		Layout:   slices.Clone(s.Format.Layout),
		Encoding: s.Format.Encoding,
	}}, nil
}

type decoder struct {
	ctx    context.Context
	format audio.Format
	dec    *dts.Decoder // Created from the first packet, and again after Reset.

	// Boxing a slice in an interface allocates, so each block type is boxed
	// once. The plane headers are the decoder's own and keep their place.
	floats     audio.Buffer[float32]
	floatBlock audio.Block
	ints       audio.Buffer[int32]
	intBlock   audio.Block
}

var _ media.PreRoller = (*decoder)(nil)

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller.
func (d *decoder) PreRoll() int64 { return PreRoll }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset forgets the filter and extension state. The next packet must be one
// the stream can start from, as the first one was.
func (d *decoder) Reset() error {
	d.dec = nil
	return nil
}

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.dec == nil {
		dec, err := dts.NewDecoder(p.Data)
		if err != nil {
			return classify(err)
		}
		if got := dec.PCMFormat(); !got.Equal(d.format) {
			return fmt.Errorf("media: dts: %w: the packet holds %+v, the stream says %+v", audio.ErrFormat, got, d.format)
		}
		d.dec = dec
	}
	out, err := d.dec.Decode(p.Data)
	if err != nil {
		return classify(err)
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	switch block := out.(type) {
	case audio.Buffer[float32]:
		if block.Frames() == 0 {
			return nil
		}
		if len(d.floats) != len(block) || &d.floats[0] != &block[0] {
			d.floats, d.floatBlock = block, block
		}
		return emit(d.floatBlock)
	case audio.Buffer[int32]:
		if block.Frames() == 0 {
			return nil
		}
		if len(d.ints) != len(block) || &d.ints[0] != &block[0] {
			d.ints, d.intBlock = block, block
		}
		return emit(d.intBlock)
	default:
		return fmt.Errorf("media: dts: unexpected block type %T", out)
	}
}
