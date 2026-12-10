package c64

import (
	"sync"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6526"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/vic"
)

// The KERNAL reset to the READY prompt takes about 2.1 million cycles, most
// of them the RAM test, and always ends in the same state for the same
// standard, CIA revision and CPU model. The first machine of each kind runs
// it and keeps the result; the next ones copy that. The chips and the SID
// get no accesses from the copy, only the state the reset left.

// resetKey names what the state after the reset depends on.
type resetKey struct {
	std Standard
	cia CIAModel
	cpu mos6510.Model
}

// resetState is the machine after the reset.
type resetState struct {
	cpu                    mos6510.CPU
	cia1, cia2             mos6526.Chip
	vic                    vic.Chip
	colour                 [1024]byte
	ioVisible, charVisible bool
	ev1, ev2, evVIC        uint64
}

var (
	resetMu    sync.Mutex
	resetCache = map[resetKey]*resetState{}
)

func cachedReset(k resetKey) *resetState {
	resetMu.Lock()
	defer resetMu.Unlock()
	return resetCache[k]
}

func storeReset(k resetKey, s *resetState) {
	resetMu.Lock()
	defer resetMu.Unlock()
	resetCache[k] = s
}

// capture copies the state of the machine.
func (m *Machine) capture() *resetState {
	s := &resetState{
		cia1: *m.cia1, cia2: *m.cia2, vic: *m.vic, colour: m.colour,
		ioVisible: m.ioVisible, charVisible: m.charVisible,
		ev1: m.ev1, ev2: m.ev2, evVIC: m.evVIC,
	}
	s.cpu.CopyState(m.cpu)
	return s
}

// restore sets the machine to a captured state. The ROM images, the SIDs and
// the bus wiring of m stay.
func (m *Machine) restore(s *resetState) {
	m.cpu.CopyState(&s.cpu)
	*m.cia1, *m.cia2, *m.vic = s.cia1, s.cia2, s.vic
	m.colour = s.colour
	m.ioVisible, m.charVisible = s.ioVisible, s.charVisible
	m.ev1, m.ev2, m.evVIC = s.ev1, s.ev2, s.evVIC
}
