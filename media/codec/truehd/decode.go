package truehd

import (
	"context"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

type decoder struct {
	ctx    context.Context
	format audio.Format
	dec    kernel
	primed bool // The first packet after a start was checked against format.

	// Boxing a slice in an interface allocates, so the block is boxed once.
	// The kernel re-slices its own plane headers on every call, so the boxed
	// block follows them.
	planes audio.Buffer[int32]
	block  audio.Block
}

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset forgets the predictor state and any earlier error. The next packet
// must carry a major sync, as the first one did.
func (d *decoder) Reset() error {
	d.dec = kernel{}
	d.primed = false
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
	if !d.primed {
		if got := d.dec.PCMFormat(); got.RateHz != d.format.RateHz || !slices.Equal(got.Layout, d.format.Layout) {
			return fmt.Errorf("media: %s: %w: the packet holds %d Hz %v, the stream says %d Hz %v",
				ID, audio.ErrFormat, got.RateHz, got.Layout, d.format.RateHz, d.format.Layout)
		}
		d.primed = true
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
