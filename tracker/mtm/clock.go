package mtm

import "github.com/BeatGlow/audio/tracker"

const (
	rowTimerQuantum   = 320 // GF1 timer 2, in microseconds.
	ticksPerNativeRow = 16
	effectInterval    = 20080 // GF1 timer 1 reload of 5, in microseconds.
	firstEffect       = 12120
)

type nativeClock struct {
	rowEnd, effect  int64
	reload, pending int64
	boundaries      []int64
}

func (c *nativeClock) reset() {
	boundaries := c.boundaries[:0]
	*c = nativeClock{effect: firstEffect, reload: timerReload(125), boundaries: boundaries}
}

func timerReload(command uint8) int64 {
	bpm := int64(command)
	if command < 32 {
		bpm = 750 / bpm
	}
	// The editor rounds up when mapping BPM to the timer 2 counter.
	return (2930 + bpm - 1) / bpm
}

func frameAt(microseconds int64, rate int) int64 {
	seconds, remainder := microseconds/1_000_000, microseconds%1_000_000
	return seconds*int64(rate) + remainder*int64(rate)/1_000_000
}

func (c *nativeClock) schedule(ctx *tracker.TickContext) error {
	if ctx.Tick() == 0 {
		old := c.reload
		if c.pending != 0 {
			c.reload, c.pending = c.pending, 0
		}
		// The current timer interval and the next scheduled interval keep
		// their old reload. The remaining 14 use the new value.
		c.rowEnd += rowTimerQuantum * (2*old + (ticksPerNativeRow-2)*c.reload)
		end := frameAt(c.rowEnd, ctx.RateHz())
		c.boundaries = c.boundaries[:0]
		previous := ctx.Frame()
		for c.effect < c.rowEnd {
			frame := frameAt(c.effect, ctx.RateHz())
			if previous < frame && frame < end {
				c.boundaries = append(c.boundaries, frame)
				previous = frame
			}
			c.effect += effectInterval
		}
		c.boundaries = append(c.boundaries, end)
		if err := ctx.SetSpeed(len(c.boundaries)); err != nil {
			return err
		}
	}
	return ctx.SetTickFrames(c.boundaries[ctx.Tick()] - ctx.Frame())
}
