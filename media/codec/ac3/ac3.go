package ac3

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
)

// Codec IDs.
const (
	ID         media.CodecID = "ac3"
	EnhancedID media.CodecID = "eac3"
)

// FramesPerBlock is the number of samples in one audio block.
const FramesPerBlock = dolby.BlockLength

// FramesPerSyncframe is the number of samples in a full AC-3 syncframe,
// which an E-AC-3 syncframe can hold in whole or in part.
const FramesPerSyncframe = dolby.FrameLength

// Codec decodes AC-3, or E-AC-3 when Enhanced is set. Codec{} and
// Codec{Enhanced: true} are registered.
type Codec struct {
	Enhanced bool
}

var _ media.DecodeCodec = Codec{}

func init() {
	media.RegisterCodec(Codec{})
	media.RegisterCodec(Codec{Enhanced: true})
}

// ID implements media.Codec.
func (c Codec) ID() media.CodecID {
	if c.Enhanced {
		return EnhancedID
	}
	return ID
}

// NewDecoder implements media.DecodeCodec.
func (c Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.Config) != 0 {
		return nil, fmt.Errorf("media: %s: %w: the configuration must be empty", c.ID(), media.ErrUnsupported)
	}
	if s.Format.RateHz <= 0 || len(s.Format.Layout) == 0 {
		return nil, fmt.Errorf("media: %s: %w: the stream needs a rate and a channel layout", c.ID(), audio.ErrFormat)
	}
	d := &decoder{ctx: ctx, id: c.ID(), enhanced: c.Enhanced}
	d.format = audio.Format{
		RateHz:   s.Format.RateHz,
		Layout:   slices.Clone(s.Format.Layout),
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
	return d, nil
}

// classify marks the decoder's unsupported errors, as the decoder
// does with media.ErrUnsupported.
func classify(id media.CodecID, err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("media: %s: %w", id, err)
	if errors.Is(err, dolby.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}
