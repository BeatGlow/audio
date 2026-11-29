package alac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	impl "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/audiocodec"
)

func init() {
	audiocodec.RegisterSourceProbe()
	audio.RegisterFormatProbe("ALAC", 12, mp4.Sniff, audiocodec.OpenBackend)
}

// Decoder reads one stream of native ALAC PCM.
type Decoder impl.Decoder

// Open opens a native decoder at the input's current position.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	d, err := impl.Open(ctx, r)
	return (*Decoder)(d), err
}

func (d *Decoder) PCMFormat() audio.Format { return (*impl.Decoder)(d).PCMFormat() }
func (d *Decoder) Format() (int, int)      { return (*impl.Decoder)(d).Format() }
func (d *Decoder) Close() error            { return (*impl.Decoder)(d).Close() }
func (d *Decoder) NextBlock() (audio.Block[int32], error) {
	block, err := (*impl.Decoder)(d).NextBlock()
	return audio.Block[int32](block.Int32), err
}
func (d *Decoder) Decode(consume func([][]int32)) error { return (*impl.Decoder)(d).Decode(consume) }

const MaxPacketSize = impl.MaxPacketSize

var (
	ErrConfig       = impl.ErrConfig
	ErrNoTrack      = impl.ErrNoTrack
	ErrDecode       = impl.ErrDecode
	ErrSeekRequired = impl.ErrSeekRequired
)

type PacketConfig impl.PacketConfig

func ParseMagicCookie(cookie []byte) (PacketConfig, error) {
	config, err := impl.ParseMagicCookie(cookie)
	return PacketConfig(config), err
}
