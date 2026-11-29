package xm

// ChannelState reports a channel's selected instrument, sounding sample slot,
// native period and volume before applying the volume envelope.
type ChannelState struct {
	Instrument, Sample             uint8
	Period, Volume, PlaybackPeriod int
}

// AppendChannelStates appends the state after the most recent tick.
func (r *Replay[T]) AppendChannelStates(dst []ChannelState) []ChannelState {
	for _, state := range r.channels {
		dst = append(dst, ChannelState{state.instrument, state.sample, state.period, state.volume, state.playbackPeriod})
	}
	return dst
}
