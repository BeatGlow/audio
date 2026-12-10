package synth

// Region selection of the wavetable engine: triggers, round robins, random
// ranges, key switches, controller gates and release triggers. See
// [Selection] for the semantics of each condition; this file keeps the
// state they need.
//
// Choices where the contract leaves room:
//
//   - A key in a switch range updates the switch state and counts as held
//     for SwitchDown and SwitchUp, but not for TriggerFirst and
//     TriggerLegato, and is not remembered as the previous note for
//     SwitchPrevious.
//   - SwitchLast without SwitchSet has no range to follow and is ignored.
//     A SwitchLast region plays only after a key of its range was pressed
//     or when it has a default.
//   - Held keys are the keys the engine has seen a note on for and no note
//     off yet. The engine gets note offs after sustain and sostenuto are
//     resolved, so a key held by the pedal counts as held.
//   - Release triggers evaluate their conditions at note off. Switch state
//     and held keys are those of that moment; SwitchPrevious uses the
//     previous note on that the key had when it was pressed. They draw
//     their own random number and advance their own round robin counter.
//   - A release trigger voice is not keyed, so later note offs do not touch
//     it. A region without a loop plays its sample to the end, whatever the
//     volume envelope sustain is. A looping region would never end, so it
//     starts its volume release at once instead.
//   - Release trigger voices do not take part in exclusive classes.

// wtRandSeed seeds the random number generator of region selection.
const wtRandSeed = 0x9e3779b97f4a7c15

// wtSwitchRange is one distinct key switch range of a preset.
type wtSwitchRange struct {
	lo, hi uint8
	def    OptKey
}

// wtPresetSel is the selection data derived from a preset once.
type wtPresetSel struct {
	ranges      []wtSwitchRange
	regionRange []int16 // per region, index into ranges, -1 without.
	random      bool    // some region uses a random range.
}

// wtChannelSel is the selection state of one channel.
type wtChannelSel struct {
	held     [2]uint64 // keys with a note on and no note off.
	heldPlay [2]uint64 // the same without switch keys.
	prev     int16     // key of the previous note on, -1 for none.
	last     []OptKey  // last key per switch range of the preset.
	seq      []int     // round robin counter per region.

	// Per key, from the note on: velocity (0 for no note), engine frame,
	// and the previous key at that time.
	onVel  [128]uint8
	onPos  [128]int64
	onPrev [128]int16
	// keyUp marks the keys whose TriggerReleaseKey regions keyUp started
	// while a pedal held the note.
	keyUp [2]uint64
	// alt is the value ModSourceAlternate takes at the next note on, and
	// onAlt the one the latest note of each key took.
	alt   uint8
	onAlt [128]uint8
	// earlier holds the notes of keys struck again while a pedal held
	// them, whose TriggerRelease regions wait for the pedal (see noteOn).
	earlier []wtEarlierNote
}

// wtEarlierNote is the note on state of an earlier note of a key that a
// pedal still holds: velocity, engine frame, previous key and alternate.
type wtEarlierNote struct {
	key, vel, alt uint8
	prev          int16
	pos           int64
}

func buildPresetSel(p *Preset) wtPresetSel {
	s := wtPresetSel{regionRange: make([]int16, len(p.Regions))}
	for i := range p.Regions {
		sel := &p.Regions[i].Selection
		s.regionRange[i] = -1
		if sel.RandLo != 0 || sel.RandHi != 0 {
			s.random = true
		}
		if !sel.SwitchSet {
			continue
		}
		j := -1
		for k := range s.ranges {
			if s.ranges[k].lo == sel.SwitchLo && s.ranges[k].hi == sel.SwitchHi {
				j = k
				break
			}
		}
		if j < 0 {
			j = len(s.ranges)
			s.ranges = append(s.ranges, wtSwitchRange{lo: sel.SwitchLo, hi: sel.SwitchHi})
		}
		if !s.ranges[j].def.Set && sel.SwitchDefault.Set {
			s.ranges[j].def = sel.SwitchDefault
		}
		s.regionRange[i] = int16(j)
	}
	return s
}

// initSelect sizes the selection state for the presets of the engine.
func (e *wtEngine) initSelect() {
	e.sel = make([]wtPresetSel, len(e.wt.Presets))
	maxRanges, maxRegions := 0, 0
	for i := range e.wt.Presets {
		e.sel[i] = buildPresetSel(&e.wt.Presets[i])
		maxRanges = max(maxRanges, len(e.sel[i].ranges))
		maxRegions = max(maxRegions, len(e.wt.Presets[i].Regions))
	}
	for ch := range e.chanSel {
		e.chanSel[ch].last = make([]OptKey, 0, maxRanges)
		e.chanSel[ch].seq = make([]int, 0, maxRegions)
		e.chanSel[ch].earlier = make([]wtEarlierNote, 0, 8)
	}
	e.play = make([]bool, maxRegions)
}

// resetSelect clears the selection state of a channel for its preset.
func (e *wtEngine) resetSelect(channel uint8) {
	cs := &e.chanSel[channel]
	cs.held, cs.heldPlay = [2]uint64{}, [2]uint64{}
	cs.prev, cs.alt = -1, 0
	cs.onVel = [128]uint8{}
	cs.keyUp = [2]uint64{}
	cs.earlier = cs.earlier[:0]
	cs.last = cs.last[:0]
	cs.seq = cs.seq[:0]
	pi := e.presets[channel]
	if pi < 0 {
		return
	}
	s := &e.sel[pi]
	for _, r := range s.ranges {
		cs.last = append(cs.last, r.def)
	}
	for range e.wt.Presets[pi].Regions {
		cs.seq = append(cs.seq, 0)
	}
}

// random draws a number from [0, 1) from the engine generator, which is
// seeded with a constant at reset so that renders repeat.
func (e *wtEngine) random() float64 {
	x := e.rng
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	e.rng = x
	return float64((x*0x2545f4914f6cdd1d)>>11) / (1 << 53)
}

func keyBit(m *[2]uint64, key uint8) bool { return m[key>>6]&(1<<(key&63)) != 0 }

func setKeyBit(m *[2]uint64, key uint8, on bool) {
	if on {
		m[key>>6] |= 1 << (key & 63)
	} else {
		m[key>>6] &^= 1 << (key & 63)
	}
}

// otherHeld reports whether a key other than key is in the mask.
func otherHeld(m [2]uint64, key uint8) bool {
	setKeyBit(&m, key, false)
	return m[0]|m[1] != 0
}

// inSwitchRange reports whether key is in a switch range of the preset.
func (s *wtPresetSel) inSwitchRange(key uint8) bool {
	for _, r := range s.ranges {
		if key >= r.lo && key <= r.hi {
			return true
		}
	}
	return false
}

// passes reports whether the conditions of region ri other than the
// trigger and the round robin hold. prev is the previous note on key, -1
// for none. It does not change any state.
func (e *wtEngine) passes(channel uint8, s *wtPresetSel, ri int, r *Region, key uint8, rnd float64, prev int16) bool {
	sel := &r.Selection
	cs := &e.chanSel[channel]
	ri16 := s.regionRange[ri]
	if ri16 >= 0 {
		if key >= sel.SwitchLo && key <= sel.SwitchHi {
			return false // the switch key itself is silent.
		}
		if sel.SwitchLast.Set {
			l := cs.last[ri16]
			if !l.Set || l.Key != sel.SwitchLast.Key {
				return false
			}
		}
	}
	if sel.SwitchDown.Set && !keyBit(&cs.held, sel.SwitchDown.Key) {
		return false
	}
	if sel.SwitchUp.Set && keyBit(&cs.held, sel.SwitchUp.Key) {
		return false
	}
	if sel.SwitchPrevious.Set && (prev < 0 || uint8(prev) != sel.SwitchPrevious.Key) {
		return false
	}
	if sel.RandLo != 0 || sel.RandHi != 0 {
		if rnd < sel.RandLo || rnd >= sel.RandHi {
			return false
		}
	}
	if len(sel.CC) > 0 {
		p := &e.params[channel]
		for _, c := range sel.CC {
			if v := p.cc[c.CC&127]; v < c.Lo || v > c.Hi {
				return false
			}
		}
	}
	return true
}

// roundRobin counts a note for region ri and reports whether it is the
// region's turn. Call it only for notes that passed every other condition.
func (e *wtEngine) roundRobin(channel uint8, ri int, sel *Selection) bool {
	if sel.SeqLength <= 1 {
		return true
	}
	cs := &e.chanSel[channel]
	n := cs.seq[ri]
	cs.seq[ri]++
	return n%sel.SeqLength == max(sel.SeqPosition, 1)-1
}

// selectNoteOn marks in e.play the regions of the preset that start at a
// note on, and updates the selection state of the channel.
func (e *wtEngine) selectNoteOn(channel uint8, pi int, key, velocity uint8) {
	cs := &e.chanSel[channel]
	s := &e.sel[pi]
	regions := e.wt.Presets[pi].Regions
	isSwitch := s.inSwitchRange(key)
	for i, r := range s.ranges {
		if key >= r.lo && key <= r.hi {
			cs.last[i] = OptKey{Key: key, Set: true}
		}
	}
	prev := cs.prev
	setKeyBit(&cs.held, key, true)
	var rnd float64
	if s.random {
		rnd = e.random()
	}
	for ri := range regions {
		r := &regions[ri]
		play := false
		switch r.Selection.Trigger {
		case TriggerAttack, TriggerFirst, TriggerLegato:
			play = regionMatches(r, key, velocity)
			if play && r.Selection.Trigger != TriggerAttack {
				play = otherHeld(cs.heldPlay, key) == (r.Selection.Trigger == TriggerLegato)
			}
			play = play && e.passes(channel, s, ri, r, key, rnd, prev) && e.roundRobin(channel, ri, &r.Selection)
		}
		e.play[ri] = play
	}
	cs.onVel[key], cs.onPos[key], cs.onPrev[key] = velocity, e.pos, prev
	cs.onAlt[key] = cs.alt
	cs.alt ^= 1
	if !isSwitch {
		setKeyBit(&cs.heldPlay, key, true)
		cs.prev = int16(key)
	}
}

// keyUp starts the TriggerReleaseKey voices of a key that went up while a
// pedal holds its note; the engine's note off follows when the pedal lets
// go.
func (e *wtEngine) keyUp(channel, key uint8) {
	channel &= 15
	key &= 127
	e.markUp(channel, key)
	cs := &e.chanSel[channel]
	pi := e.presets[channel]
	if pi < 0 || cs.onVel[key] == 0 {
		return
	}
	setKeyBit(&cs.keyUp, key, true)
	e.releaseVoices(channel, pi, key, cs.onVel[key], TriggerReleaseKey)
}

// startRelease starts the release trigger voices of a key that went up:
// those of its earlier notes that a pedal held (see deferRelease), then
// TriggerRelease, and TriggerReleaseKey unless keyUp started those already.
func (e *wtEngine) startRelease(channel uint8, pi int, key uint8) {
	e.releaseEarlier(channel, pi, key)
	cs := &e.chanSel[channel]
	velocity := cs.onVel[key]
	cs.onVel[key] = 0
	done := keyBit(&cs.keyUp, key)
	setKeyBit(&cs.keyUp, key, false)
	setKeyBit(&cs.held, key, false)
	setKeyBit(&cs.heldPlay, key, false)
	if velocity == 0 {
		return
	}
	e.releaseVoices(channel, pi, key, velocity, TriggerRelease)
	if !done {
		e.releaseVoices(channel, pi, key, velocity, TriggerReleaseKey)
	}
}

// deferRelease keeps the note of a key that went up under a pedal (keyUp)
// and is struck again, so that its TriggerRelease regions start when the
// pedal releases it (releaseEarlier) rather than at the new note on. Its
// TriggerReleaseKey regions started at keyUp.
func (e *wtEngine) deferRelease(channel, key uint8) {
	cs := &e.chanSel[channel]
	if v := cs.onVel[key]; v != 0 {
		cs.earlier = append(cs.earlier, wtEarlierNote{key: key, vel: v, alt: cs.onAlt[key], prev: cs.onPrev[key], pos: cs.onPos[key]})
	}
	cs.onVel[key] = 0
	setKeyBit(&cs.keyUp, key, false)
	setKeyBit(&cs.held, key, false)
	setKeyBit(&cs.heldPlay, key, false)
}

// releaseEarlier starts the TriggerRelease regions of the earlier notes of
// a key that deferRelease kept, one set per note, each with its own note on
// state.
func (e *wtEngine) releaseEarlier(channel uint8, pi int, key uint8) {
	cs := &e.chanSel[channel]
	if len(cs.earlier) == 0 {
		return
	}
	vel, alt, prev, pos := cs.onVel[key], cs.onAlt[key], cs.onPrev[key], cs.onPos[key]
	n := cs.earlier[:0]
	for _, x := range cs.earlier {
		if x.key != key {
			n = append(n, x)
			continue
		}
		cs.onAlt[key], cs.onPrev[key], cs.onPos[key] = x.alt, x.prev, x.pos
		e.releaseVoices(channel, pi, key, x.vel, TriggerRelease)
	}
	cs.earlier = n
	cs.onVel[key], cs.onAlt[key], cs.onPrev[key], cs.onPos[key] = vel, alt, prev, pos
}

// releaseVoices starts the voices of the regions with the trigger for a
// key that went up after a note on at velocity.
func (e *wtEngine) releaseVoices(channel uint8, pi int, key, velocity uint8, trig RegionTrigger) {
	cs := &e.chanSel[channel]
	s := &e.sel[pi]
	regions := e.wt.Presets[pi].Regions
	var rnd float64
	if s.random {
		rnd = e.random()
	}
	seconds := float64(e.pos-cs.onPos[key]) / e.rate
	fresh := e.stamp + 1
	for ri := range regions {
		r := &regions[ri]
		if r.Selection.Trigger != trig || !regionMatches(r, key, velocity) ||
			!e.passes(channel, s, ri, r, key, rnd, cs.onPrev[key]) || !e.roundRobin(channel, ri, &r.Selection) {
			continue
		}
		if r.Sample < 0 || r.Sample >= len(e.wt.Samples) || len(e.wt.Samples[r.Sample].Data) == 0 {
			continue
		}
		extra := max(r.Selection.ReleaseDecay, 0) * seconds
		v, mate := e.startVoices(r, &e.wt.Samples[r.Sample], channel, key, velocity, e.drawNote(r, key, velocity, channel), fresh, extra)
		for _, v := range [2]*wtVoice{v, mate} {
			if v == nil {
				continue
			}
			v.oneShot = true
			if v.looping {
				v.release(e.pos, 0)
			}
		}
	}
}
