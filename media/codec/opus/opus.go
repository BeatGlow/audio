package opus

import (
	"context"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "opus"

// RateHz is the decoder's output rate and the stream's TimeBase.
const RateHz = 48000

// SeekPreRoll is the pre-roll of the decoder, in ticks.
const SeekPreRoll = opus.SeekPreRoll

// Codec decodes and encodes Opus. The zero value is registered.
type Codec struct{}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// classify wraps a decoder error with the package name and marks the
// unsupported ones.
func classify(err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("media: opus: %w", err)
	if errors.Is(err, opus.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return audio.ErrNilContext
	}
	return ctx.Err()
}
