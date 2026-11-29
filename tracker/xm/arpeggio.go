package xm

func (r *Replay[T]) arpeggioPeriod(ch *channelState, remaining int, param uint8) int {
	// FT2's 16-entry table spills into the following table at high
	// speeds. Slot 16 reads zero. Slots 17 to 31 select the low nibble.
	step := 2
	if remaining < 16 {
		step = remaining % 3
	} else if remaining == 16 {
		step = 0
	}
	if step == 0 {
		return ch.period
	}
	offset := int(param & 15)
	if step == 1 {
		offset = int(param >> 4)
	}

	return r.quantizedPeriod(ch, offset)
}

func (r *Replay[T]) quantizedPeriod(ch *channelState, offset int) int {
	// Find the nearest native note before applying the semitone offset.
	// FastTracker's search uses an eight-octave upper bound.
	const searchEnd = 8 * 12 * 16
	fine := (int(ch.fineTune) >> 3) + 16
	lower, upper := 0, searchEnd
	for range 8 {
		index := ((lower+upper)/2)&^15 + fine
		if ch.period >= r.periodAtIndex(max(0, index-8)) {
			upper = (index - fine) &^ 15
		} else {
			lower = (index - fine) &^ 15
		}
	}
	index := lower + fine + offset*16
	if index >= searchEnd+14 {
		index = searchEnd + 15
	}
	return r.periodAtIndex(index)
}

func (r *Replay[T]) periodAtIndex(index int) int {
	if r.module.Flags&1 != 0 {
		return (1936 - index) * 4
	}
	return int(amigaPeriods[index])
}
