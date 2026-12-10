package vorbis

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/xiph"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "vorbis"

// DefaultQuality is the quality an encoder uses when Codec.Quality is zero.
const DefaultQuality = 3

// Codec decodes and encodes Vorbis. The zero value is registered.
type Codec struct {
	// Quality is the VBR quality of an encoder on a scale from -1 to 10.
	// The zero value selects DefaultQuality.
	Quality float64
}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

var errConfig = media.Corruptf("invalid Xiph-laced Vorbis headers")

// Headers splits Stream.Config into the identification, comment and setup
// packets, which borrow from config.
func Headers(config []byte) ([3][]byte, error) {
	var headers [3][]byte
	packets, err := xiph.Unlace(config, len(headers))
	if err != nil {
		return headers, errConfig
	}
	copy(headers[:], packets)
	return headers, nil
}

// Config joins the header packets in Xiph lacing.
func Config(headers [3][]byte) []byte { return xiph.Lace(headers[:]) }

// Layout returns the Vorbis I speaker order for one through eight channels,
// or discrete channel labels for larger layouts.
func Layout(channels int) audio.Layout { return xiph.VorbisLayout(channels) }

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return audio.ErrNilContext
	}
	return ctx.Err()
}

func errFrameCount() error {
	return fmt.Errorf("%w: Vorbis granule exceeds 63 bits", media.ErrFrameCount)
}
