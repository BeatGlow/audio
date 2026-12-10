package aac

import (
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "aac"

// FramesPerPacket is the number of core samples in one access unit.
const FramesPerPacket = aaclc.SamplesPerFrame

// Codec decodes and encodes AAC. The zero value is registered.
type Codec struct {
	// BitrateKbps limits the raw AAC bitrate of an encoder before any
	// transport header. Zero uses up to 96 kb/s per channel, subject to the
	// AAC-LC buffer limit.
	BitrateKbps int
}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	return newDecoder(ctx, s)
}
