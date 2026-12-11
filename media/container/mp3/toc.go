package mp3

import (
	"errors"
	"io"
	"math"

	core "github.com/BeatGlow/audio/internal/mp3"

	"github.com/BeatGlow/audio/media"
)

// seekByte returns the byte offset that holds sample pts of the stream, which
// total ticks long. With an Xing seek table it interpolates in the table as
// the Xing description gives: percent = 100 * pts / total, a = floor(percent),
// fx = toc[a] + (toc[a+1] - toc[a]) * (percent - a), where toc[100] is 256, and
// offset = tag frame + fx / 256 * bytes. Without one the position is linear
// between the first frame and the end of the audio.
func (d *demuxer) seekByte(pts int64) int64 {
	frac := float64(pts) / float64(d.total)
	if !d.hasTOC {
		end := d.end
		if d.tagBytes > 0 && d.tagAt+d.tagBytes > d.firstAt && d.tagAt+d.tagBytes <= d.end {
			end = d.tagAt + d.tagBytes
		}
		return d.firstAt + int64(frac*float64(end-d.firstAt))
	}
	percent := 100 * frac
	a := min(max(int(math.Floor(percent)), 0), 99)
	fa := float64(d.toc[a])
	fb := 256.0
	if a < 99 {
		fb = float64(d.toc[a+1])
	}
	fx := fa + (fb-fa)*(percent-float64(a))
	span := d.tagBytes
	if span <= 0 {
		span = d.end - d.tagAt
	}
	return d.tagAt + int64(fx/256*float64(span))
}

// seekNear moves to the frame that starts near the byte position of sample pts,
// without reading the frame headers before it. The landed position is
// approximate: it is the frame at the interpolated offset, not the frame that
// holds pts, and the returned tick is that of the target frame index
// pts / spf. Packets that follow carry the true byte offsets.
func (d *demuxer) seekNear(pts int64) (int64, error) {
	if d.total <= 0 {
		return 0, errorf("%w: no length to seek by", media.ErrUnsupported)
	}
	pts = min(pts, d.total-1)
	off := min(max(d.seekByte(pts), d.firstAt), d.end-1)
	at := d.firstAt
	if off > d.firstAt {
		var err error
		if at, err = d.findFrame(off); err != nil && errors.Is(err, core.ErrCorruptStream) {
			// Past the start of the last frame. Search from the 4 KiB before.
			at, err = d.findFrame(max(off-seekBudget, d.firstAt))
		}
		if err != nil {
			return 0, err
		}
	}
	i := pts / d.spf
	d.fr.point(io.NewSectionReader(d.at, at, d.size-at), at)
	d.has, d.terminal, d.n = false, nil, i
	return i * d.spf, nil
}
