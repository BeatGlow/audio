package sfz

import (
	"strconv"

	"github.com/BeatGlow/audio/synth"
)

// Note on controller modulation of the generators: the engine sums these
// once at note on (see synth.ModDestDelay and the destinations after it).

// noteOnDelay adds the modulators of delay_ccN, in seconds.
func (p *parser) noteOnDelay(c *conv, r *synth.Region) {
	for _, ref := range p.ccRefs(c, "delay") {
		if ref.value != 0 {
			p.add(r, synth.Modulator{Source: ref.input(), Dest: synth.ModDestDelay, Amount: clamp(ref.value, -100, 100)})
		}
	}
}

// lfoNoteOn adds the modulators of lfoN_delay_onccX (seconds),
// lfoN_fade_onccX (seconds) and lfoN_phase_onccX (cycles) for the LFO idx.
func (p *parser) lfoNoteOn(c *conv, r *synth.Region, pre string, idx int) {
	for _, d := range []struct {
		name string
		dest synth.ModDest
	}{
		{"delay", synth.ModDestLFODelay},
		{"fade", synth.ModDestLFOFade},
		{"phase", synth.ModDestLFOPhase},
	} {
		for _, ref := range p.ccRefs(c, pre+d.name) {
			if ref.value != 0 {
				p.add(r, synth.Modulator{Source: ref.input(), Dest: d.dest, DestIndex: uint8(idx), Amount: clamp(ref.value, -100, 100)})
			}
		}
	}
}

// egNoteOn returns the modulators of egN_timeX_onccY (seconds),
// egN_levelX_onccY and egN_shapeX_onccY for the envelope idx of points
// points. The caller adds them once it keeps the envelope, as their index
// would point at another one otherwise. A point the envelope does not have
// is skipped.
func (p *parser) egNoteOn(c *conv, pre string, idx, points int) []synth.Modulator {
	var out []synth.Modulator
	for i := 0; i < points; i++ {
		for _, d := range []struct {
			name string
			dest synth.ModDest
		}{
			{"time", synth.ModDestEnvelopeTime},
			{"level", synth.ModDestEnvelopeLevel},
			{"shape", synth.ModDestEnvelopeShape},
		} {
			for _, ref := range p.ccRefs(c, pre+"_"+d.name+strconv.Itoa(i)) {
				if ref.value != 0 {
					out = append(out, synth.Modulator{
						Source: ref.input(), Dest: d.dest,
						DestIndex: uint8(idx), DestPoint: uint8(min(i, 255)), Amount: ref.value,
					})
				}
			}
		}
	}
	return out
}

// ampegDynamic sets when the controller opcodes of the ampeg_ times that the
// region got from index first on are evaluated. As in sforzando 1.982 (C:
// matches the sforzando render, over the sfzformat.com text), attack, hold
// and decay take the controller
// value at the start of their stage and release the value at note off, with
// or without ampeg_dynamic, through [synth.Region.DynamicVolumeEnvelope];
// delay takes the note on value unless ampeg_dynamic=1, which makes it follow
// the controller during the delay and a stage under way continue at the new
// time ([synth.Region.DynamicVolumeRunning]). The sustain level keeps its
// note on value.
func (p *parser) ampegDynamic(c *conv, r *synth.Region, first int) {
	dynamic := c.has("ampeg_dynamic") && c.num("ampeg_dynamic", 0) != 0
	late, delay := false, false
	for i := first; i < len(r.Modulators); i++ {
		m := &r.Modulators[i]
		if m.Source.Source.NoteConstant() && m.AmountSource.Source.NoteConstant() {
			continue
		}
		switch m.Dest {
		case synth.ModDestVolAttack, synth.ModDestVolHold, synth.ModDestVolDecay, synth.ModDestVolRelease:
			late = true
		case synth.ModDestVolDelay:
			delay = true
		}
	}
	r.DynamicVolumeEnvelope = late || (dynamic && delay)
	r.DynamicVolumeRunning = dynamic && r.DynamicVolumeEnvelope
}
