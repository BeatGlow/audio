package truehd

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"

	internal "github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "truehd"

// Codec decodes Dolby TrueHD.
type Codec struct{}

var _ media.DecodeCodec = Codec{}

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.Config) != 0 {
		return nil, fmt.Errorf("media: %s: %w: the configuration must be empty", ID, media.ErrUnsupported)
	}
	if s.Format.RateHz <= 0 || len(s.Format.Layout) == 0 {
		return nil, fmt.Errorf("media: %s: %w: the stream needs a rate and a channel layout", ID, audio.ErrFormat)
	}
	return &decoder{
		ctx: ctx,
		format: audio.Format{
			RateHz:   s.Format.RateHz,
			Layout:   slices.Clone(s.Format.Layout),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
		},
	}, nil
}

// classify marks the decoder's unsupported errors, as audio does
// does with media.ErrUnsupported.
func classify(err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("media: %s: %w", ID, err)
	if errors.Is(err, internal.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

// kernel is the reconstruction core shared with the older decoder.
type kernel = internal.Decoder
