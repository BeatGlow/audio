package mod

import "github.com/BeatGlow/audio/media/sequencer"

// ProTracker moves its internal cursor on tick zero. Pattern delays keep
// replaying the old cells while that cursor moves, so it can differ from the
// row that the player is still rendering.
type rowPosition struct {
	order, row, delay int
	orderJump         bool
	end               bool
}

type rowCommands struct {
	order, row, delay              int
	jump, breakPattern, loop, stop bool
}

func (r *Replay[T]) patternLoop(state *channelState, count int, flow *rowCommands) {
	if count == 0 {
		state.loopRow = r.next.row
		return
	}
	if state.loopCount == 0 {
		state.loopCount = count
	} else {
		state.loopCount--
	}
	if state.loopCount > 0 {
		flow.row, flow.loop = state.loopRow, true
	}
}

func (r *Replay[T]) advanceRow(ctx *sequencer.TickContext, flow rowCommands) error {
	next := &r.next
	var loopKey uint64
	for i, channel := range r.channels {
		// Each channel contributes six bits of loop row and four of count.
		loopKey |= uint64(channel.loopRow<<4|channel.loopCount) << (10 * i)
	}
	if err := ctx.SetOrderLoopKey(loopKey); err != nil {
		return err
	}
	if flow.stop {
		// ProTracker renders the F00 tick before stopping.
		if err := ctx.SetSpeed(1); err != nil {
			return err
		}
		if err := ctx.RepeatRow(0); err != nil {
			return err
		}
		ctx.EndSong()
		return nil
	}
	if flow.delay > 0 {
		next.delay = flow.delay
		if err := ctx.RepeatRow(flow.delay); err != nil {
			return err
		}
	}
	if ctx.RowRepeat() >= next.delay {
		next.row++
	}
	if flow.loop {
		next.row = flow.row
		// E6x and Bxx/Dxx share the pattern-break row register. The loop
		// consumes that value before an order change reads it.
		flow.row = 0
	}
	if flow.breakPattern || next.row >= rows {
		next.order++
		next.row = flow.row
		// A pattern break is an explicit order transition, even when it
		// goes to the adjacent order. Keep it across delayed row cycles.
		next.orderJump = next.orderJump || flow.breakPattern
		if flow.jump {
			next.order = flow.order
		}
		next.end = next.order >= int(r.module.SongLength)
		if r.dialect == NoiseTracker && next.order == int(r.module.SongLength) {
			next.order, next.row = 0, 0
			if r.module.Restart < r.module.SongLength {
				next.order = int(r.module.Restart)
			}
			next.orderJump, next.end = true, false
		}
	}
	if ctx.RowRepeat() < next.delay {
		return nil
	}
	pos := ctx.Position()
	switch {
	case next.end:
		ctx.EndSong()
	case next.orderJump || next.order != pos.Order && next.order != pos.Order+1:
		if err := ctx.JumpOrder(next.order); err != nil {
			return err
		}
		return ctx.BreakPattern(next.row)
	case next.order != pos.Order && (next.row != 0 || pos.Row != rows-1):
		return ctx.BreakPattern(next.row)
	case next.order == pos.Order && next.row != pos.Row+1:
		return ctx.LoopRow(next.row)
	}
	return nil
}
