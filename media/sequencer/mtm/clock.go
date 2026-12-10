package mtm

import "github.com/BeatGlow/audio/media/sequencer"

const (
	rowTimerQuantum   = 320 // GF1 timer 2, in microseconds.
	ticksPerNativeRow = 16
	effectInterval    = 20080 // GF1 timer 1 reload of 5, in microseconds.
	firstEffectIRQ    = 12480
	effectFrameLead   = 360 // Output frame alignment measured from the first note write.
)

type nativeClock struct {
	rowEnd, effect  int64
	reload, pending int64
	boundaries      []int64
}

func (c *nativeClock) reset() {
	boundaries := c.boundaries[:0]
	*c = nativeClock{
		effect:     firstEffectIRQ,
		reload:     timerReload(125),
		boundaries: boundaries,
	}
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

func (c *nativeClock) schedule(ctx *sequencer.TickContext) error {
	if ctx.Tick() == 0 {
		old := c.reload
		if c.pending != 0 {
			c.reload, c.pending = c.pending, 0
		}
		// The current timer interval and the next scheduled interval keep
		// their old reload. The remaining 14 use the new value.
		start := c.rowEnd
		oldInterval := rowTimerQuantum * old
		interval := rowTimerQuantum * c.reload
		c.rowEnd += 2*oldInterval + (ticksPerNativeRow-2)*interval
		end := frameAt(c.rowEnd, ctx.RateHz())
		c.boundaries = c.boundaries[:0]
		previous := ctx.Frame()
		for c.effect < c.rowEnd {
			phase := c.effect - start
			// The frame alignment must not move an effect IRQ to the
			// preceding row when it follows the row IRQ by less than the lead.
			frame := max(frameAt(c.effect-effectFrameLead, ctx.RateHz()), ctx.Frame()+1)
			// When both GF1 timer bits are set, the editor services
			// timer 2 first and clears both pending bits.
			if phase > 0 && previous < frame && frame < end && !rowTimerIRQ(phase, oldInterval, interval) {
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

func rowTimerIRQ(phase, oldInterval, interval int64) bool {
	if phase <= 2*oldInterval {
		return phase > 0 && phase%oldInterval == 0
	}
	return phase <= 2*oldInterval+(ticksPerNativeRow-2)*interval && (phase-2*oldInterval)%interval == 0
}
