package synth

import "math"

// Note delay and per-note random variation of the wavetable engine.
//
// Region.Delay and the random ranges are resolved at note on, one draw per
// started region, in the order pitch, gain, delay, start. A zero range draws
// nothing, so regions without ranges leave the random sequence of region
// selection alone.
//
// A region with a delay above zero does not take a voice at note on. The
// engine queues the note and starts the voice on the frame the delay ends, as
// a note on at that frame would, so the envelopes start there. A note off for
// the key before that frame removes the queued note: "If the region receives
// a note-off message before delay time, the region won't play" (sfzformat.com
// delay, tag S; tag W: sforzando 1.982 and sfizz play nothing for delay=0.5
// with the note off at 0.2 s). A Region.OneShot note stays queued and plays:
// "In ARIA, if loop_mode is set to one_shot, the region will play regardless
// of whether a note-off message is received or not" (the same page). A held
// sustain pedal postpones the note off above the engine, so it keeps the
// note. Sound off and reset remove the queued notes of the channel. A full
// queue drops the new note. Release trigger voices take the pitch, gain and
// start draws but not the delay. Exclusive classes cut at note on, not when
// the delayed voice starts.

// wtMaxPending is the number of delayed notes the engine can hold.
const wtMaxPending = 256

// wtDraw is the per-note variation of one region.
type wtDraw struct {
	delay float64 // seconds, from Delay and DelayRandom, at least 0.
	cents float64 // added to the pitch.
	gain  float64 // dB added to the level, positive is louder.
	start int     // frames added to Region.Start.
	x     wtNoteX // the note constants of the modulators.
	// spread is the channel mix of one voice of a stereo pair, and paired
	// marks the voice as half of one. Set by startVoices, see
	// wavetable_stereo.go.
	spread float64
	paired bool
}

// wtPending is a note waiting for its delay to end.
type wtPending struct {
	due      int64 // engine frame to start at.
	r        *Region
	s        *SampleData
	channel  uint8
	key      uint8
	velocity uint8
	draw     wtDraw
	up       bool // the key went up under a pedal (keyUp) before the start.
}

func (e *wtEngine) drawRange(rr RandomRange) float64 {
	if rr.Lo == 0 && rr.Hi == 0 {
		return 0
	}
	return rr.Lo + (rr.Hi-rr.Lo)*e.random()
}

// drawNote draws the variation of a region for a note on.
func (e *wtEngine) drawNote(r *Region, key, velocity, channel uint8) wtDraw {
	var d wtDraw
	if len(r.Modulators) > 0 {
		d.x = e.noteX(r, key, channel)
	}
	d.cents = e.drawRange(r.PitchRandom)
	d.gain = e.drawRange(r.GainRandom)
	delay := r.Delay
	if len(r.Modulators) > 0 {
		delay += e.delayMod(r, key, velocity, &e.params[channel&15], d.x)
	}
	d.delay = max(delay+e.drawRange(r.DelayRandom), 0)
	d.start = int(math.Round(e.drawRange(r.StartRandom)))
	return d
}

// deferNote queues a delayed note. It reports false when the queue is full.
func (e *wtEngine) deferNote(r *Region, s *SampleData, channel, key, velocity uint8, d wtDraw) bool {
	if len(e.pending) >= wtMaxPending {
		return false
	}
	frames := int64(math.Ceil(min(d.delay, 3600) * e.rate))
	e.pending = append(e.pending, wtPending{
		due: e.pos + frames, r: r, s: s,
		channel: channel, key: key, velocity: velocity, draw: d,
	})
	return true
}

// startDue starts the queued notes whose delay has ended.
func (e *wtEngine) startDue() {
	for i := 0; i < len(e.pending); {
		p := e.pending[i]
		if p.due > e.pos {
			i++
			continue
		}
		e.pending = append(e.pending[:i], e.pending[i+1:]...)
		v, mate := e.startVoices(p.r, p.s, p.channel, p.key, p.velocity, p.draw, e.stamp+1, 0)
		if p.up && v != nil {
			v.up = true
			if mate != nil {
				mate.up = true
			}
		}
	}
}

// untilDue is the number of frames to the next queued start, at most max.
func (e *wtEngine) untilDue(max int) int {
	for i := range e.pending {
		max = min(max, int(e.pending[i].due-e.pos))
	}
	return max
}

// dropPending removes the queued notes of a channel, and with key >= 0 only
// those of that key.
func (e *wtEngine) dropPending(channel uint8, key int) {
	n := e.pending[:0]
	for _, p := range e.pending {
		if p.channel != channel || (key >= 0 && int(p.key) != key) {
			n = append(n, p)
		}
	}
	e.pending = n
}

// offPending removes the queued notes of a key at its note off, except
// those of Region.OneShot. With upOnly it removes only those whose key went
// up under a pedal.
func (e *wtEngine) offPending(channel, key uint8, upOnly bool) {
	n := e.pending[:0]
	for _, p := range e.pending {
		if p.channel != channel || p.key != key || p.r.OneShot || upOnly && !p.up {
			n = append(n, p)
		}
	}
	e.pending = n
}

// markUp marks the voices and queued notes of a key that went up under a
// pedal.
func (e *wtEngine) markUp(channel, key uint8) {
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.keyed && v.channel == channel && v.key == key {
			v.up = true
		}
	}
	for i := range e.pending {
		if p := &e.pending[i]; p.channel == channel && p.key == key {
			p.up = true
		}
	}
}
