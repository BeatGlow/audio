package flac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/audiocodec"
	impl "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func init() {
	audiocodec.RegisterSourceProbe()
	audio.RegisterFormat("FLAC", "fLaC", audiocodec.OpenBackend)
}

// Decoder reads one stream of native FLAC PCM.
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

func OpenWithTags(ctx context.Context, r io.Reader) (*Decoder, tagdata.Result, error) {
	d, tags, err := impl.OpenWithTags(ctx, r)
	return (*Decoder)(d), tags, err
}

func ReadTags(source io.ReaderAt, size int64) (tagdata.Result, error) {
	return impl.ReadTags(source, size)
}
func (d *Decoder) FrameCount() (int64, bool) { return (*impl.Decoder)(d).FrameCount() }
func (d *Decoder) BufferedInput() int        { return (*impl.Decoder)(d).BufferedInput() }
