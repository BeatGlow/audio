package alac

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio"
	core "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "alac"

// ConfigSize is the size of Stream.Config, the ALACSpecificConfig.
const ConfigSize = core.ConfigSize

// FramesPerPacket is the number of sample frames in a full packet.
const FramesPerPacket = core.FramesPerPacket

func init() { media.RegisterCodec(Codec{}) }

// Codec decodes and encodes ALAC packets. The zero value is registered.
type Codec struct{}

var (
	_ media.DecodeCodec = Codec{}
	_ media.EncodeCodec = Codec{}
)

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if s.Codec != ID {
		return nil, fmt.Errorf("alac: %w: codec %q", media.ErrUnsupported, s.Codec)
	}
	cfg, err := core.ParseMagicCookie(s.Config)
	if err != nil {
		return nil, fmt.Errorf("alac: %w", err)
	}
	d, err := core.NewPacketDecoder(cfg)
	if err != nil {
		return nil, fmt.Errorf("alac: %w", err)
	}
	return &decoder{ctx: ctx, d: d}, nil
}

type decoder struct {
	ctx   context.Context
	d     *core.PacketDecoder
	block audio.Block // The planes boxed once.
}

func (d *decoder) PCMFormat() audio.Format { return d.d.PCMFormat() }

// Decode decodes one packet and emits it as audio.Buffer[int32].
func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	planes, err := d.d.Decode(p.Data)
	if err != nil {
		return fmt.Errorf("alac: %w", err)
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	d.block = planes
	return emit(d.block)
}

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Reset() error                        { return nil }
func (d *decoder) Close() error                        { return nil }
