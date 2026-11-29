package mod

// ChannelState is a read-only snapshot of a MOD replay's sample selection and
// effect registers. Sample is the selected one-based slot. The sample may
// differ from the currently sounding voice when a cell selects a slot
// without triggering a note.
type ChannelState struct {
	Sample                uint8
	Period, Volume        int
	Offset, Length        int64
	LoopStart, LoopLength int64
}

// ChannelStates reports the native registers after the most recent tick.
func (r *Replay[T]) ChannelStates() [channels]ChannelState {
	var snapshots [channels]ChannelState
	for i, state := range r.channels {
		snapshot := ChannelState{
			Sample: state.sample,
			Period: state.period & 0xfff,
			Volume: state.volume,
		}
		if state.sample != 0 {
			sample := r.module.Samples[state.sample-1]
			snapshot.Offset, snapshot.Length = state.start, state.end-state.start
			snapshot.LoopStart, snapshot.LoopLength = sample.LoopStart, max(sample.LoopLength, 2)
		}
		snapshots[i] = snapshot
	}
	return snapshots
}

// ClockState reports the speed and BPM currently in effect. The scheduled
// CIA interval changes at the tick following an Fxx tempo command.
func (r *Replay[T]) ClockState() (speed, bpm uint8) { return r.speed, r.tempo }
