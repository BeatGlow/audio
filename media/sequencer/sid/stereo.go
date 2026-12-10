package sid

import (
	"math"
	"slices"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/resample"
)

// defaultWidth is the stereo width when no option sets one: the mono mix.
// Most tunes with several SIDs use the extra chips for more voices, not for
// stereo, and their headers cannot say which they mean.
const defaultWidth = 0.0

// panPositions returns where the chips of a tune sit in the stereo field,
// from -1 (left) to +1 (right), at full width. A PSID or RSID version 5
// header gives the layout: its panning layout and mode place every chip, up to
// 15 of them, as the SID file format document tabulates (S: HVSC
// SID_file_format.txt). Earlier headers say nothing about panning, so the
// order of the chips decides (C). Two chips are hard left and right, as
// sidplayfp plays them (W: libsidplayfp 3.1.2, black box). Three chips are
// left, center and right in chip order, as sidplayfp plays them and as the
// version 5 "L/C/R" layout has them. More chips are all centered. A single chip is
// centered; its tune is never panned.
func panPositions(f *psid.File) []float64 {
	chips := len(f.SIDAddrs) + 1
	if pans, ok := f.Pan(chips); ok {
		pos := make([]float64, chips)
		for i, p := range pans {
			pos[i] = float64(p)
		}
		return pos
	}
	switch chips {
	case 2:
		return []float64{-1, 1}
	case 3:
		return []float64{-1, 0, 1}
	}
	return make([]float64, chips)
}

// panGains returns the left and right gain of a chip at position pos for a
// stereo width in [0, 1]. The law is equal power: with theta running from 0
// (left) to pi/2 (right), the gains are proportional to cos(theta) and
// sin(theta), so the power of a chip does not change as it moves and a
// centered chip is 3 dB down on each side of a hard-panned one. The common
// factor 1/cos(pi(1-w)/4) makes the outermost chip unity on its side at every
// width and unity on both sides at width 0, the mono mix. No gain exceeds
// 1, so a channel never peaks above the mono mix, which sums all chips at
// unity, and panning adds no clipping.
func panGains(pos, width float64) (l, r float64) {
	theta := (pos*width + 1) * math.Pi / 4
	k := 1 / math.Cos((1-width)*math.Pi/4)
	return k * math.Cos(theta), k * math.Sin(theta)
}

// renderer turns the chip streams of a player into output channels. A tune
// with one chip, or a width of zero, gets one resampler and one signal for
// both channels, exactly as a mono mix. Otherwise each channel has its own
// resampler fed with the gain-weighted sum of the chips.
type renderer struct {
	left, right *resample.Resampler // right is nil for a mono mix.
	wl, wr      []int32
	rate        int
	clock       int
	pos         []float64 // Chip positions at full width.
	width       float64
}

// newRenderer builds the resamplers for a tune whose chips sit at pos. A renderer
// of an earlier player with the same parameters may be passed as old; it is
// reset and returned, as designing a resampler costs more than a restart should.
func newRenderer(clock, rate int, pos []float64, width float64, old *renderer) (*renderer, error) {
	// With one chip, or every chip centered, panning has nothing to do: the
	// mono mix keeps their level and costs one resampler.
	if len(pos) < 2 || width <= 0 || !slices.ContainsFunc(pos, func(p float64) bool { return p != 0 }) {
		width = 0
	}
	if old != nil && old.clock == clock && old.rate == rate && old.width == width && slices.Equal(old.pos, pos) {
		old.reset()
		return old, nil
	}
	cfg := resample.Config{ClockHz: clock, OutputHz: rate, Gain: 1}
	left, err := resample.New(cfg)
	if err != nil {
		return nil, err
	}
	r := &renderer{left: left, rate: rate, clock: clock, pos: pos, width: width}
	if width == 0 {
		return r, nil
	}
	if r.right, err = resample.New(cfg); err != nil {
		return nil, err
	}
	for _, p := range pos {
		l, rt := panGains(p, width)
		r.wl = append(r.wl, resample.Weight(l))
		r.wr = append(r.wr, resample.Weight(rt))
	}
	return r, nil
}

func (r *renderer) stereo() bool { return r.right != nil }

func (r *renderer) reset() {
	r.left.Reset()
	if r.right != nil {
		r.right.Reset()
	}
}

// process appends the frames for srcs to the channel buffers. The right
// buffer is untouched for a mono mix.
func (r *renderer) process(l, rt []float32, srcs [][]int32) ([]float32, []float32) {
	if r.right == nil {
		return r.left.Process(l, srcs...), rt
	}
	return r.left.ProcessWeighted(l, r.wl, srcs...), r.right.ProcessWeighted(rt, r.wr, srcs...)
}
