package ac3

import (
	"context"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
)

type decoder struct {
	ctx      context.Context
	id       media.CodecID
	enhanced bool
	format   audio.Format
	dec      *dolby.Decoder // Created from the first packet, and again after Reset.

	// Boxing a slice in an interface allocates, so the block is boxed once.
	// The plane headers are the decoder's own and keep their place.
	planes audio.Buffer[float32]
	block  audio.Block
}

var _ media.PreRoller = (*decoder)(nil)

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller. The transform overlaps each block with
// the one before it and the dither generator runs on, so decoding starts one
// syncframe early.
func (d *decoder) PreRoll() int64 { return FramesPerSyncframe }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset forgets the overlap and dither state and any earlier error. The next
// packet must start a program, as the first one did.
func (d *decoder) Reset() error {
	d.dec = nil
	return nil
}

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.dec == nil {
		dec, err := dolby.NewDecoder(p.Data, d.enhanced)
		if err != nil {
			return classify(d.id, err)
		}
		if got := dec.PCMFormat(); got.RateHz != d.format.RateHz || !slices.Equal(got.Layout, d.format.Layout) {
			return fmt.Errorf("media: %s: %w: the packet holds %d Hz %v, the stream says %d Hz %v",
				d.id, audio.ErrFormat, got.RateHz, got.Layout, d.format.RateHz, d.format.Layout)
		}
		d.dec = dec
	}
	block, err := d.dec.Decode(p.Data)
	if err != nil {
		return classify(d.id, err)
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
