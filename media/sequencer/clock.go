package sequencer

import (
	"errors"
	"math"
	"math/bits"
)

// fixedTick is a tick length in unsigned 32.32 output frames.
type fixedTick uint64

func quantizeTick(seconds float64, rate int) (fixedTick, error) {
	frames := seconds * float64(rate)
	scaled := math.Round(math.Ldexp(frames, 32))
	if !(frames >= 1 && scaled < 0x1p64) {
		return 0, errors.New("sequencer: tick duration must fit 32.32 frames and span at least one frame")
	}
	return fixedTick(scaled), nil
}

type tickClock struct {
	whole    int64
	fraction uint32
}

func (c *tickClock) advance(length fixedTick, truncate bool) (int64, error) {
	fraction, carry := bits.Add32(c.fraction, uint32(length), 0)
	whole := int64(length>>32) + int64(carry)
	round := int64(fraction >> 31)
	if truncate {
		round = 0
	}
	if c.whole > math.MaxInt64-whole-round {
		return 0, errors.New("sequencer: frame position overflow")
	}
	c.whole += whole
	c.fraction = fraction
	return c.whole + round, nil
}

type rowFlow struct {
	jump, breakRow, loop int
	extraTicks           int
	end                  bool
}

func noFlow() rowFlow {
	return rowFlow{
		jump:     -1,
		breakRow: -1,
		loop:     -1,
	}
}

// next resolves row transitions against the complete order list.
func (f rowFlow) next(pos Position, rows []int) (next Position, end bool, err error) {
	if f.end {
		return pos, true, nil
	}
	switch {
	case f.jump >= 0:
		if f.jump >= len(rows) {
			return pos, false, errors.New("jump order is out of range")
		}
		next.Order, next.Row = f.jump, max(0, f.breakRow)
	case f.breakRow >= 0:
		next.Order, next.Row = pos.Order+1, f.breakRow
	case f.loop >= 0:
		next.Order, next.Row = pos.Order, f.loop
	case pos.Row+1 < rows[pos.Order]:
		next.Order, next.Row = pos.Order, pos.Row+1
	default:
		next.Order = pos.Order + 1
	}
	if next.Order == len(rows) {
		return pos, true, nil
	}
	if next.Row >= rows[next.Order] {
		return pos, false, errors.New("row is out of range")
	}
	return next, false, nil
}
