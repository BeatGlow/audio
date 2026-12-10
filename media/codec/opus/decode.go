package opus

import (
	"bytes"
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/media"
)

// NewDecoder implements media.DecodeCodec. Stream.Config must hold the
// identification header.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	d := &decoder{ctx: ctx, head: bytes.Clone(s.Config)}
	if err := d.Reset(); err != nil {
		return nil, err
	}
	d.format = d.dec.PCMFormat()
	return d, nil
}

type decoder struct {
	ctx    context.Context
	head   []byte
	dec    *opus.Decoder
	format audio.Format

	// Boxing a slice in an interface allocates, so the block is boxed once.
	// The plane headers are the decoder's own and keep their place.
	planes audio.Buffer[float32]
	block  audio.Block
}

var _ media.PreRoller = (*decoder)(nil)

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller.
func (d *decoder) PreRoll() int64 { return SeekPreRoll }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset starts a new decoder from the identification header, which clears an
// earlier error.
func (d *decoder) Reset() error {
	dec, err := opus.NewDecoder(d.head)
	if err != nil {
		return classify(err)
	}
	d.dec = dec
	return nil
}

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	block, err := d.dec.Decode(p.Data)
	if err != nil {
		return classify(err)
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if block.Frames() == 0 {
		return nil
	}
	if len(d.planes) != len(block) || &d.planes[0] != &block[0] {
		d.planes, d.block = block, block
	}
	return emit(d.block)
}
