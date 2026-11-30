package mod

// ChannelState is a read-only snapshot of a MOD replay's sample selection and
// effect registers. Sample is the selected one-based slot. The sample may
// differ from the currently sounding voice when a cell selects a slot
// without triggering a note. Period and Volume are the replayer base values.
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

// OutputChannelStates reports the same sample registers as ChannelStates and
// the period and volume last written to Paula. These values include temporary
// arpeggio, vibrato, glissando and tremolo changes.
func (r *Replay[T]) OutputChannelStates() [channels]ChannelState {
	snapshots := r.ChannelStates()
	for i, state := range r.channels {
		snapshots[i].Period = state.outputPeriod
		snapshots[i].Volume = state.outputVolume
	}
	return snapshots
}

// ClockState reports the speed and BPM currently in effect. VBlank reports
// 125 for PAL and 150 for NTSC. CIA tempo changes take effect on the tick
// following the command, and PC tempo changes take effect on the same tick.
func (r *Replay[T]) ClockState() (speed, bpm uint8) {
	if r.pc != nil {
		return r.pc.speed, r.pc.bpm
	}
	return r.speed, r.tempo
}
