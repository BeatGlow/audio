package synth

import (
	"math"
	"testing"
)

// Every GENMIDI melodic voice sounds the equal-tempered pitch of its note
// (A4 = 440 Hz, DMX notes one octave above MIDI) to within half an F-number
// step. The pitch of the written block and F-number is
// f = fnum * 49716 / 2^(20-block) (S: YM3812 Application Manual, section
// 3-1-8 Block/F-Number, pp. 17-18: F = fmus * 2^19 / fsam / 2^(b-1), with
// fsam = 3.58 MHz / 72 = 49716 Hz).
func TestOPLGenMIDIPitchMatchesFNumberFormula(t *testing.T) {
	for program := range oplGMPrograms {
		ins := &oplGMPrograms[program]
		if ins.fixed {
			continue
		}
		for key := uint8(12); key <= 108; key++ {
			e := newOPLEngine(oplTestRate)
			e.programChange(0, 0, uint8(program))
			e.noteOn(0, key, 100)
			for i := range 1 + btoi(ins.twoVoice) {
				vp := &ins.voices[i]
				note := float64(oplFoldNote(int(key) + int(vp.noteOffset)))
				if i == 1 {
					note += float64(ins.tune) / 64
				}
				// The engine keeps notes in DMX notes 0 to 95, so a second
				// voice at either end loses its fine tune.
				note = min(max(note, 0), 95)
				want := 440 * math.Exp2((note+12-69)/12)
				slot := -1
				for s := range e.voices {
					if e.voices[s].state == oplKeyed && e.voices[s].patch == &vp.patch {
						slot = s
					}
				}
				if slot < 0 {
					t.Fatalf("program %d key %d voice %d did not start", program, key, i)
				}
				v := e.voices[slot]
				block := int(v.keyOff>>2) & 7
				fnum := int(v.keyOff&3)<<8 | int(v.fnum)
				step := 49716 / math.Exp2(float64(20-block))
				if got := float64(fnum) * step; math.Abs(got-want) > step/2 {
					t.Fatalf("program %d key %d voice %d: block %d F-number %d sound %.3f Hz, want %.3f Hz", program, key, i, block, fnum, got, want)
				}
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
