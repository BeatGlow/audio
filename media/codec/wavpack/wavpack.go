package wavpack

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/wavpack"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "wavpack"

// Codec decodes WavPack PCM.
type Codec struct{}

var _ media.DecodeCodec = Codec{}

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

func classify(err error) error {
	err = fmt.Errorf("media: wavpack: %w", err)
	if errors.Is(err, media.ErrUnsupported) {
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
	core, info, err := wavpack.NewPCMDecoder(s.Config)
	if err != nil {
		return nil, classify(err)
	}
	return &decoder{ctx: ctx, core: core, format: info.Format()}, nil
}

type decoder struct {
	ctx    context.Context
	core   *wavpack.PCMDecoder
	format audio.Format
}

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// Reset does nothing: packets carry no state.
func (d *decoder) Reset() error { return nil }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	block, err := d.core.Decode(d.ctx, p.Data, p.PTS)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("media: wavpack: %w", err)
	}
	return emit(block)
}
