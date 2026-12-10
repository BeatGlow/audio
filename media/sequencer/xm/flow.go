package xm

import "github.com/BeatGlow/audio/media/sequencer"

// FastTracker's pattern loop and pattern break share a row latch.
type nativeRowFlow struct {
	order, row int
	loop, jump bool
}

func (r *Replay[T]) patternLoop(row int, channel *channelState, count int) {
	switch {
	case count == 0:
		channel.loopStart = row
		return
	case channel.loopRemaining == 0:
		channel.loopRemaining = count
	default:
		channel.loopRemaining--
	}
	if channel.loopRemaining != 0 {
		r.flow.row, r.flow.loop = channel.loopStart, true
	}
}

func (r *Replay[T]) commitRowFlow(ctx *sequencer.TickContext, rows int) error {
	flow := &r.flow
	if !flow.jump && flow.loop && flow.row < rows {
		return ctx.LoopRow(flow.row)
	}
	if !flow.jump && !flow.loop && ctx.Position().Row+1 < rows {
		return nil
	}
	if flow.order == len(r.module.Orders) {
		if r.remainingPlays == 0 {
			flow.row = 0
			ctx.EndSong()
			return nil
		}
		r.remainingPlays--
		flow.order = r.module.Restart
		if flow.order < 0 || flow.order >= len(r.module.Orders) {
			flow.order = 0
		}
	}
	row := flow.row
	flow.row = 0
	pattern := r.module.Orders[flow.order]
	if row >= len(r.module.Patterns[pattern]) {
		row = 0
	}
	if err := ctx.JumpOrder(flow.order); err != nil {
		return err
	}
	return ctx.BreakPattern(row)
}
