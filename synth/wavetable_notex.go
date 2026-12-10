package synth

// Note constants of the modulators: the sources ModSourceRandom through
// ModSourceKeyDeltaAbs. They are resolved once per started voice, in
// drawNote, so that a delayed note keeps the values of its note on.
//
// The random sources draw from the engine generator, but only when a
// modulator of the region reads them, so that other regions leave the
// random sequence alone. The draws come first in drawNote: unipolar, then
// bipolar, before the pitch, gain, delay and start ones.

// wtNoteX are the note constants of one voice.
type wtNoteX struct {
	uni, bip float64
	alt      uint8
	delta    int16 // the key minus the previous key, 0 for the first note.
}

// noteX resolves the note constants that r reads for the note on of key on
// channel, which selectNoteOn has already recorded.
func (e *wtEngine) noteX(r *Region, key, channel uint8) wtNoteX {
	var uni, bip, alt, kd bool
	for i := range r.Modulators {
		m := &r.Modulators[i]
		for _, s := range [2]ModSource{m.Source.Source, m.AmountSource.Source} {
			switch s {
			case ModSourceRandom:
				uni = true
			case ModSourceRandomBipolar:
				bip = true
			case ModSourceAlternate:
				alt = true
			case ModSourceKeyDelta, ModSourceKeyDeltaAbs:
				kd = true
			}
		}
	}
	var x wtNoteX
	if uni {
		x.uni = e.random()
	}
	if bip {
		x.bip = 2*e.random() - 1
	}
	cs := &e.chanSel[channel&15]
	if alt {
		x.alt = cs.onAlt[key&127]
	}
	if kd {
		if prev := cs.onPrev[key&127]; prev >= 0 {
			x.delta = int16(int(key) - int(prev))
		}
	}
	return x
}
