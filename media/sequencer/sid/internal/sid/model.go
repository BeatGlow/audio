package sid

import "fmt"

// Model selects the chip revision.
type Model uint8

// Chip revisions.
const (
	Model6581 Model = iota
	Model8580
)

// String returns the part number.
func (m Model) String() string {
	switch m {
	case Model6581:
		return "6581"
	case Model8580:
		return "8580"
	}
	return fmt.Sprintf("Model(%d)", uint8(m))
}

// modelParams holds the digital differences between the revisions. All
// values are fitted to measurements of the reference chip (see
// ref_test.go), none comes from a document:
//
//   - busDecay: cycles a value written to the bus is still read back from
//     write-only registers.
//   - waveHold: cycles the output of a voice is held after its waveform
//     selection became 0.
//   - fillStart, fillStep, fillBit1: the noise register refill while the
//     test bit is held. Ones spread upward through the register: bit 1 is
//     set after fillBit1 cycles, a bit above a set bit after fillStart, and
//     each further bit fillStep cycles later (see fillLFSR).
type modelParams struct {
	busDecay  uint32
	waveHold  uint32
	holdStep  uint32
	fillStart uint32
	fillStep  uint32
	fillBit1  uint32
}

var params = [...]modelParams{
	Model6581: {busDecay: 7424, waveHold: 54000, holdStep: 1400, fillStart: 50000, fillStep: 15000, fillBit1: 5000},
	Model8580: {busDecay: 663552, waveHold: 800000, holdStep: 50000, fillStart: 986000, fillStep: 314300, fillBit1: 100000},
}

// fillDone returns the number of cycles of test after which the noise
// register is all ones.
func (p *modelParams) fillDone() uint32 { return p.fillStart + 23*p.fillStep }

// holdAt returns the held waveform output v after age clocks. At waveHold
// and every holdStep clocks after it, each bit is ANDed with the bit above
// it, so a run of ones loses its top bit per step and an isolated one
// vanishes in the first step.
func (p modelParams) holdAt(v uint16, age uint32) uint16 {
	if age < p.waveHold {
		return v
	}
	for n := (age-p.waveHold)/p.holdStep + 1; n > 0 && v != 0; n-- {
		v &= v >> 1
	}
	return v
}

// holdEnd is the age at which the last bit of the held output has decayed.
func (p modelParams) holdEnd() uint32 { return p.waveHold + 11*p.holdStep }
