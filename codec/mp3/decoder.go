package mp3

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/audiocodec"
	impl "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func init() {
	audiocodec.RegisterSourceProbe()

	audio.RegisterFormatProbe("MP3", 4, func(prefix []byte) bool {
		if len(prefix) < 4 {
			return false
		}
		frames, _ := impl.FrameFormat(prefix)
		return string(prefix[:3]) == impl.ID3Signature || frames != 0
	}, audiocodec.OpenBackend)
}

// Decoder reads one stream of native MP3 PCM.
type Decoder impl.StreamDecoder

// Open opens a native decoder at the input's current position.
func Open(ctx context.Context, r io.Reader) (*Decoder, error) {
	d, err := impl.Open(ctx, r)
	return (*Decoder)(d), err
}

func (d *Decoder) PCMFormat() audio.Format { return (*impl.StreamDecoder)(d).PCMFormat() }
func (d *Decoder) Format() (int, int)      { return (*impl.StreamDecoder)(d).Format() }
func (d *Decoder) Close() error            { return (*impl.StreamDecoder)(d).Close() }
func (d *Decoder) NextBlock() (audio.Block[float32], error) {
	block, err := (*impl.StreamDecoder)(d).NextBlock()
	return audio.Block[float32](block.Float32), err
}
func (d *Decoder) Decode(consume func([][]int32)) error {
	return (*impl.StreamDecoder)(d).Decode(consume)
}

const (
	ID3Signature  = impl.ID3Signature
	ID3HeaderSize = impl.ID3HeaderSize
	HeaderSize    = impl.HeaderSize
)

var (
	ErrCorruptStream    = impl.ErrCorruptStream
	ErrUnsupportedLayer = impl.ErrUnsupportedLayer
	ErrFrameLimit       = impl.ErrFrameLimit
)

func ID3v2Size(header []byte) (int64, bool) { return impl.ID3v2Size(header) }
func FrameFormat(header []byte) (int, int)  { return impl.FrameFormat(header) }
func Probe(input io.ReaderAt, size, offset int64) (int, error) {
	return impl.Probe(input, size, offset)
}

func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	return impl.ReadTags(source, size)
}
func (d *Decoder) FrameCount() (int64, bool) { return (*impl.StreamDecoder)(d).FrameCount() }
func (d *Decoder) BufferedInput() int        { return (*impl.StreamDecoder)(d).BufferedInput() }
