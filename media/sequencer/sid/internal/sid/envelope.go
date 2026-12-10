package sid

// Envelope states.
const (
	stateAttack uint8 = iota
	stateDecay        // decay, then hold at the sustain level
	stateRelease
)

const rateMask = 0x7fff // the rate counter is 15 bits wide

// Envelope state after reset. The level is the pattern the reference chip
// shows after reset; ENV3 reads it back. The rate counter value makes the
// first release step of rate 0 (period 9) come 4 cycles after reset.
const (
	envReset     = 0xaa
	envResetRate = 5
)

// rateTable holds the rate counter period in cycles for each of the 16
// attack, decay and release settings.
//
// Derivation. The data sheet gives the attack time from 0 to peak for each
// setting at a 1 MHz phi2: 2, 8, 16, 24, 38, 56, 68, 80, 100, 250, 500, 800,
// 1000, 3000, 5000 and 8000 ms. The envelope counter is 8 bits and the
// ramp takes about 256 counter ticks, so a rate counter period of
//
//	P ~ t_attack * 1 MHz / 256
//
// gives the time. In integers floor(t*1000/256)+1 is 8, 32, 63, 94, 149,
// 219, 266, 313, 391, 977, 1954, 3126, 3907, 11719, 19532 and 31251. The
// published periods below are those values or up to two cycles above
// them. The data sheet times are rounded to two digits, which covers the
// difference. The table is the published list (W: Hermit's SID-Article),
// not a result of the formula; TestRateTable keeps the two within 2 cycles.
// U: the exact values are not verified beyond that margin.
//
// Decay and release times in the data sheet are 3 times the attack times.
// That follows from the exponential counter below: a full fall from 255
// to 0 takes 756 rate ticks against 255 for the attack (see expThresholds).
var rateTable = [16]uint16{
	9, 32, 63, 95, 149, 220, 267, 313, 392, 977, 1954, 3126, 3907, 11720,
	19532, 31251,
}

// expThresholds lists the levels at which the exponential counter period
// changes and the period set there: 255 and 0 give 1, then 93, 54, 26, 14
// and 6 give 2, 4, 8, 16 and 30. They hold for levels below the next higher
// threshold: 1 above 93, 2 from 93 to 55, 4 from 54 to 27, 8 from 26 to 15,
// 16 from 14 to 7 and 30 from 6 to 1 (W: SID_schematics wiki,
// Exponential-Divider page for the levels; Hermit's SID-Article for the
// periods). U: whether a threshold level itself takes the new period.
var expThresholds = [...]struct{ level, period uint8 }{
	{255, 1}, {93, 2}, {54, 4}, {26, 8}, {14, 16}, {6, 30}, {0, 1},
}

// expPeriodAt returns the period set when the level changes to l, and
// whether l is a threshold. The period is only updated at the threshold
// levels, so it can be stale: an attack that stops above 93 leaves the
// period of the highest threshold it passed.
func expPeriodAt(l uint8) (uint8, bool) {
	p := expAt[l]
	return p, p != 0
}

// expAt maps a level to the period set there, 0 for a level that is not a
// threshold.
var expAt = func() (t [256]uint8) {
	for _, x := range expThresholds {
		t[x.level] = x.period
	}
	return
}()

// nextTh maps a level to the highest threshold level below it.
var nextTh = func() (t [256]uint8) {
	for l := 1; l < 256; l++ {
		for i := l - 1; i > 0; i-- {
			if expAt[i] != 0 {
				t[l] = uint8(i)
				break
			}
		}
	}
	return
}()

// expPeriodFor returns the exponential counter period for a level that is
// reached by falling through all thresholds above it. It is the period the
// counter has during a decay or release that starts at 255.
func expPeriodFor(l uint8) uint8 {
	switch {
	case l > 93:
		return 1
	case l > 54:
		return 2
	case l > 26:
		return 4
	case l > 14:
		return 8
	case l > 6:
		return 16
	case l > 0:
		return 30
	}
	return 1
}

// envLatency is the number of clocks between a write to the gate bit or to
// the AD or SR register and the clock from which the envelope generator
// uses it. Measured: a write at cycle W changes the rate counter compare
// of the clock W+5 and later, not of the clocks W+1 to W+4.
const envLatency = 5

// envGateOffLatency is the latency of clearing the gate bit: one clock less.
const envGateOffLatency = 4

// Kinds of delayed envelope writes.
const (
	wGate uint8 = iota
	wAD
	wSR
	wEarly       // internal: the attack step that comes early (see write)
	wPeriodState // internal: the state that selects the rate period
)

// envWrite is a write on its way into the envelope generator.
type envWrite struct {
	left uint8 // clocks until it takes effect
	kind uint8
	val  uint8
}

// envelope is the envelope generator of one voice.
type envelope struct {
	pend  [4]envWrite
	npend uint8

	state   uint8
	pstate  uint8     // state that selects the rate period
	level   uint8     // 8-bit envelope counter
	rate    uint16    // 15-bit rate counter
	first   bool      // the clock after gate on: the rate compare uses the decay period
	decNext bool      // the level falls at the start of the next clock
	hold    bool      // the level fell to zero and stays there until the next gate on
	skip    bool      // the next rate counter match does not step the level
	exp     uint8     // exponential counter
	expP    uint8     // exponential counter period, set at the threshold levels
	per     [4]uint16 // rate counter periods of the attack, decay and release states
	attack  uint8     // nibbles
	decay   uint8
	release uint8
	sustain uint8 // level: nibble times 17
}

// period returns the rate counter period for the current state. It is read
// at every compare, so a register write takes effect at once and may lower
// the period below the current count (the ADSR delay bug).
func (e *envelope) period() uint16 {
	i := e.pstate
	if e.first {
		i = stateDecay
	}
	return e.per[i&3]
}

// setRates loads the rate counter periods of the three states from the
// attack, decay and release settings.
func (e *envelope) setRates() {
	e.per = [4]uint16{rateTable[e.attack&15], rateTable[e.decay&15], rateTable[e.release&15]}
}

// frozen reports that ticks cannot change the level: decay at the sustain
// level, or a level that fell to zero and is held there.
func (e *envelope) frozen() bool {
	if e.state == stateAttack {
		return false
	}
	return e.hold || (e.state == stateDecay && e.level == e.sustain)
}

// toTick returns the number of cycles until the next rate counter match,
// at least 1. The counter increments, then compares equal to the period.
// When the period was lowered below the count, the counter first runs
// through the 15-bit wrap, which is the ADSR delay bug (W: Codebase64,
// "Classic hard restart and about ADSR in general"; SID_schematics wiki,
// Envelope-Overview page).
func (e *envelope) toTick() uint64 {
	p := int(e.period())
	return uint64(((p - int(e.rate) - 1) & rateMask) + 1)
}

// step advances the envelope by one cycle.
func (e *envelope) step() {
	if e.decNext {
		e.applyDec()
	}
	e.rate = (e.rate + 1) & rateMask
	if e.rate == e.period() {
		e.rate = 0
		if e.skip {
			e.skip = false
		} else {
			e.tick()
		}
	}
	e.first = false
}

// tick is one rate counter match.
func (e *envelope) tick() {
	if e.state == stateAttack {
		e.attackStep()
		return
	}
	e.tickFall()
}

// attackStep raises the level by one; at 255 decay starts.
func (e *envelope) attackStep() {
	e.exp = 0
	if e.level < 255 {
		e.level++
		e.setPeriod()
	}
	if e.level == 255 {
		e.state, e.pstate = stateDecay, stateDecay
	}
}

// tickFall is a rate counter match in decay or release: the exponential
// counter advances and, at its period, the level falls. With a period above
// 1 the level changes one cycle after the match (measured: the rate counter
// grid itself does not shift).
func (e *envelope) tickFall() {
	e.exp++
	if e.exp >= e.expP {
		e.exp = 0
		if e.expP > 1 {
			e.decNext = !e.frozen()
		} else {
			e.dec()
		}
	}
}

// dec lowers the level by one unless it is held at zero or at the sustain
// level in decay. A level of 0 that is not held, because the gate went on
// after the level fell to 0 and no attack step has happened since, wraps to
// 255 (measured, as on the real chip).
func (e *envelope) dec() {
	if e.hold || (e.state == stateDecay && e.level == e.sustain) {
		return
	}
	e.level--
	if e.level == 0 {
		e.hold = true
	}
	e.setPeriod()
}

// applyDec applies a level change that was due one cycle after a match.
func (e *envelope) applyDec() {
	e.decNext = false
	if e.state == stateAttack {
		// The gate went on in the cycle of the match: the step is an attack
		// step (measured).
		e.attackStep()
		return
	}
	e.dec()
}

// advance steps the envelope by n cycles, equal to n calls of step.
func (e *envelope) advance(n uint64) {
	for n > 0 {
		if e.decNext {
			e.applyDec()
		}
		d := e.toTick()
		if n < d {
			e.rate = uint16((uint64(e.rate) + n) & rateMask)
			return
		}
		n -= d
		e.rate = 0
		if e.frozen() {
			// Only the exponential counter moves.
			p := uint64(e.period())
			q, r := uint64(1), n
			if n >= p {
				q, r = 1+n/p, n%p
			}
			per := uint64(e.expP)
			switch {
			case per == 1:
				e.exp = 0
			case uint64(e.exp) < per:
				e.exp = uint8((uint64(e.exp) + q) % per)
			default:
				e.exp = uint8((q - 1) % per)
			}
			e.rate = uint16(r)
			return
		}
		e.tick()
		n -= e.ticks(n)
	}
}

// ticks applies the rate counter matches that follow a match, as many as
// fit in n cycles, and returns the cycles they take. The rate counter is 0
// after a match, so the next ones come every period cycles. Attack gains
// one level per match.
func (e *envelope) ticks(n uint64) uint64 {
	p := uint64(e.period())
	m := n / p
	if e.state == stateAttack {
		m = min(m, uint64(255-e.level))
		old := e.level
		e.level += uint8(m)
		for _, t := range expThresholds { // highest threshold passed
			if t.level > old && t.level <= e.level {
				e.expP = t.period
				break
			}
		}
		if e.level == 255 {
			e.state, e.pstate = stateDecay, stateDecay
		}
		return m * p
	}
	used := uint64(0)
	for m > 0 {
		if e.decNext {
			e.applyDec()
		}
		if e.frozen() {
			break
		}
		if k := e.skipFall(m - 1); k > 0 {
			used += k
			m -= k
			continue
		}
		e.tickFall()
		used++
		m--
	}
	return used * p
}

// skipFall applies up to max rate counter matches of a decay or release in
// closed form and returns how many it took. It stops before the drop that
// reaches the next threshold level or the sustain level, and leaves the last
// of the max matches to the caller, so the one-cycle-late level change of a
// match is never left pending.
func (e *envelope) skipFall(max uint64) uint64 {
	if max == 0 || e.hold || e.level < 2 {
		return 0
	}
	tgt := nextTh[e.level]
	if e.state == stateDecay && e.sustain < e.level && e.sustain > tgt {
		tgt = e.sustain
	}
	d := uint64(e.level - tgt)
	if d < 2 {
		return 0
	}
	per, ex := uint64(e.expP), uint64(e.exp)
	first := uint64(1) // matches up to the first drop
	if ex+1 < per {
		first = per - ex
	}
	m := min(first+(d-2)*per, max)
	if m < first {
		e.exp = uint8(ex + m)
		return m
	}
	q := 1 + (m-first)/per
	e.level -= uint8(q)
	e.exp = uint8((m - first) % per)
	return m
}

// setPeriod updates the exponential counter period after a level change.
func (e *envelope) setPeriod() {
	if p, ok := expPeriodAt(e.level); ok {
		e.expP = p
	}
}

// gate applies a gate change.
func (e *envelope) gate(on bool) {
	if on {
		e.state = stateAttack
	} else {
		e.state = stateRelease
	}
}

// write queues a register write. When the queue is full the oldest write
// takes effect at once.
func (e *envelope) write(kind, val uint8) {
	left := uint8(envLatency)
	if kind == wGate && val == 0 {
		left = envGateOffLatency
	}
	if kind == wGate && val != 0 && e.state != stateAttack {
		switch lc := e.levelChangeIn(); {
		case lc == envLatency-1:
			// Gate on written 4 cycles before the level would change in
			// decay or release: the attack step comes at the 3rd cycle and
			// the match does nothing (measured).
			e.queue(envWrite{left: envLatency - 2, kind: wEarly})
		case lc == 0 && e.toTick() == envLatency-1:
			// Gate on written 4 cycles before a match that would not change
			// the level (exponential period above 1): the match acts one
			// cycle later, in the attack state (measured).
			e.queue(envWrite{left: envLatency, kind: wEarly, val: 1})
		}
	}
	e.queue(envWrite{left: left, kind: kind, val: val})
	if kind == wGate && val == 0 {
		// The level steps as release one cycle before the rate counter
		// compares against the release period (measured).
		e.queue(envWrite{left: envLatency, kind: wPeriodState, val: val})
	}
}

// levelChangeIn returns the cycles until the rate counter match that the
// next level change of a decay or release comes from, counted to the cycle
// the level changes: the match itself with an exponential period of 1, and
// the cycle after a match that reaches the exponential period (see
// tickFall). It is 0 when the next match does not change the level.
func (e *envelope) levelChangeIn() uint64 {
	t := e.toTick()
	if e.expP > 1 {
		if int(e.exp)+1 < int(e.expP) {
			return 0
		}
		t++
	}
	return t
}

// queue appends a write to the queue.
func (e *envelope) queue(w envWrite) {
	if int(e.npend) == len(e.pend) {
		e.take(e.pend[0])
		copy(e.pend[:], e.pend[1:])
		e.npend--
	}
	e.pend[e.npend] = w
	e.npend++
}

// take applies a write.
func (e *envelope) take(w envWrite) {
	switch w.kind {
	case wGate:
		e.gate(w.val != 0)
		if w.val != 0 {
			e.hold = false
			e.pstate = stateAttack
			e.first = true
		}
	case wPeriodState:
		e.pstate = stateRelease
	case wEarly:
		e.attackStep()
		e.skip = w.val == 0
	case wAD:
		e.attack, e.decay = w.val>>4, w.val&0xf
		e.setRates()
	case wSR:
		e.sustain, e.release = (w.val>>4)*17, w.val&0xf
		e.setRates()
	}
}

// clockWrites counts one clock for the queued writes and applies those that
// are due.
func (e *envelope) clockWrites() {
	if e.npend == 0 {
		return
	}
	n := uint8(0)
	for i := uint8(0); i < e.npend; i++ {
		w := e.pend[i]
		if w.left--; w.left == 0 {
			e.take(w)
			continue
		}
		e.pend[n] = w
		n++
	}
	e.npend = n
}

// skipWrites counts k clocks for the queued writes. None is due before the
// last of the k clocks (see pending).
func (e *envelope) skipWrites(k uint64) {
	for i := uint8(0); i < e.npend; i++ {
		e.pend[i].left -= uint8(k)
	}
}

// pending returns the clocks until the first queued write takes effect, or
// maxEventTime.
func (e *envelope) pending() uint64 {
	h := uint64(maxEventTime)
	for i := uint8(0); i < e.npend; i++ {
		h = min(h, uint64(e.pend[i].left))
	}
	return h
}
