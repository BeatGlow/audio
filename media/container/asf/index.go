package asf

import (
	"context"
	"io"
	"slices"

	"github.com/BeatGlow/audio/internal/wma"
)

// spacing is the least distance in samples between two checkpoints.
var spacing int64 = 1 << 12

// index counts the superframes of a stream and keeps checkpoints to seek by.
type index struct {
	blocks *blockReader
	timer  *wma.Timer
	cold   bool // A decoder can start at the checkpoints.

	points []point
	done   bool
	exact  bool  // The count covers the whole stream.
	total  int64 // Samples in the stream, when exact.
}

// newIndex returns an index for the stream, or nil when its blocks cannot be
// counted without decoding them.
func newIndex(ctx context.Context, d *demuxer) (*index, error) {
	timer, ok := wma.NewTimer(d.h.CodecConfig)
	if !ok {
		return nil, nil
	}
	b, err := openBlocks(ctx, d.file, d.h, point{})
	if err != nil {
		return nil, err
	}
	return &index{blocks: b, timer: timer, cold: wma.ColdStart(d.h.CodecConfig)}, nil
}

// scan counts the rest of the stream. A damaged stream stops the count where
// it is damaged, keeping the checkpoints before the damage; only a cancelled
// context is an error.
func (x *index) scan(ctx context.Context) error {
	for !x.done {
		if err := ctx.Err(); err != nil {
			return err
		}
		block, err := x.blocks.next()
		if err == io.EOF {
			x.done, x.exact, x.total = true, true, x.timer.Frames()
			return nil
		}
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			x.done = true
			return nil
		}
		start, startable, err := x.timer.Block(block)
		if err != nil {
			x.done = true
			return nil
		}
		last := int64(0)
		if len(x.points) > 0 {
			last = x.points[len(x.points)-1].pos
		}
		if x.cold && startable && start-last >= spacing {
			p := x.blocks.at
			p.pos = start
			x.points = append(x.points, p)
		}
	}
	return nil
}

// before returns the last checkpoint at or before pos.
func (x *index) before(pos int64) (point, bool) {
	i, found := slices.BinarySearchFunc(x.points, pos, func(p point, pos int64) int {
		switch {
		case p.pos < pos:
			return -1
		case p.pos > pos:
			return 1
		}
		return 0
	})
	if !found {
		i--
	}
	if i < 0 {
		return point{}, false
	}
	return x.points[i], true
}
