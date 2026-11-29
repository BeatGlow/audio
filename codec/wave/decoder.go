package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/audiocodec"
	impl "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func init() {
	audiocodec.RegisterSourceProbe()
	audio.RegisterFormatProbe("WAVE", 12, impl.Sniff, audiocodec.OpenBackend)
}

// Decoder reads one stream of native WAVE PCM.
type Decoder impl.Decoder

// Open opens a native decoder at the input's current position.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	d, err := impl.Open(ctx, r)
	return (*Decoder)(d), err
}

func (d *Decoder) PCMFormat() audio.Format              { return (*impl.Decoder)(d).PCMFormat() }
func (d *Decoder) Format() (int, int)                   { return (*impl.Decoder)(d).Format() }
func (d *Decoder) Close() error                         { return (*impl.Decoder)(d).Close() }
func (d *Decoder) Decode(consume func([][]int32)) error { return (*impl.Decoder)(d).Decode(consume) }

func (d *Decoder) SampleRate() int             { return (*impl.Decoder)(d).SampleRate() }
func (d *Decoder) ChannelMask() uint32         { return (*impl.Decoder)(d).ChannelMask() }
func (d *Decoder) FloatPCM() bool              { return (*impl.Decoder)(d).FloatPCM() }
func (d *Decoder) CanSeek() bool               { return (*impl.Decoder)(d).CanSeek() }
func (d *Decoder) SeekFrame(frame int64) error { return (*impl.Decoder)(d).SeekFrame(frame) }
func (d *Decoder) DecodeFloat(consume func([][]float32)) error {
	return (*impl.Decoder)(d).DecodeFloat(consume)
}
func Sniff(header []byte) bool              { return impl.Sniff(header) }
func SampleRateFromFormat(chunk []byte) int { return impl.SampleRateFromFormat(chunk) }

var (
	ErrUnsupported   = impl.ErrUnsupported
	ErrInvalidHeader = impl.ErrInvalidHeader
	ErrMetadataLimit = impl.ErrMetadataLimit
)

func OpenWithTags(ctx context.Context, r io.Reader) (*Decoder, tagdata.Result, error) {
	d, tags, err := impl.OpenWithTags(ctx, r)
	return (*Decoder)(d), tags, err
}

func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	return impl.ReadTags(source, size)
}
func (d *Decoder) FrameCount() (int64, bool) { return (*impl.Decoder)(d).FrameCount() }
func (d *Decoder) BufferedInput() int        { return (*impl.Decoder)(d).BufferedInput() }
