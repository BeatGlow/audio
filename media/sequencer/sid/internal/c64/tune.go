package c64

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

const (
	// driverSize is the RAM the driver stubs take.
	driverSize = 0x40

	// Offsets of the driver parts from the stub base.
	offInit = 0x0c
	offPlay = 0x20
)

// legacyBases are the places tried for the driver stubs of an RSID tune, in
// order: the cassette buffer, the BASIC input area and the top of RAM. They
// are the last resort of a PSID tune.
var legacyBases = []int{0x0334, 0x0200, 0xc000}

// psidDefaultBase is the driver page of a PSID tune without a relocation
// range that leaves $C000-$CFFF free: the top page of the RAM that no bank
// setting maps a ROM or I/O over. Tunes keep work data at the start of free
// ranges, such as $C000 or right after their code, but seldom at $CF00.
const psidDefaultBase = 0xcf00

// driverPage reports whether page p may hold the driver of a PSID tune. The
// SID file format reserves $0000-$03FF and the ROM areas $A000-$BFFF and
// $D000-$FFFF; the RAM left is visible under every bank setting, so the
// stubs run whatever $01 the tune leaves.
func driverPage(p int) bool {
	return p >= 0x04 && p < 0xa0 || p >= 0xc0 && p < 0xd0
}

// DriverBase picks the RAM for the stubs that the tune does not occupy. A
// machine that runs the tune must be built with it as Config.Stub.
//
// A PSID tune gets the first usable page of the relocation range of its
// header (startPage and pageLength, SID file format v2 and later). Without
// one it gets $CF00 when the tune leaves $C000-$CFFF free. A tune that
// loads into that block is likely to use the rest of it, as the init of
// Worldcup-Skiing II does, so it gets the last page of the largest run of
// usable pages outside its load range.
// An RSID tune keeps the cassette buffer at $0334.
func DriverBase(f *psid.File) (uint16, bool) {
	lo, hi := int(f.LoadAddress), int(f.LoadAddress)+len(f.Body)
	free := func(b int) bool { return hi <= b || lo >= b+driverSize }
	if !f.RSID {
		if sp, n := int(f.StartPage), int(f.PageLength); sp != 0 && sp != 0xff {
			for p := sp; p < sp+n && p < 0x100; p++ {
				if driverPage(p) && free(p<<8) {
					return uint16(p << 8), true
				}
			}
		}
		if hi <= 0xc000 || lo >= 0xd000 {
			return psidDefaultBase, true
		}
		if b, ok := largestFree(lo, hi); ok {
			return b, true
		}
	}
	for _, b := range legacyBases {
		if free(b) {
			return uint16(b), true
		}
	}
	return 0, false
}

// largestFree returns the last page of the largest run of usable pages that
// the load range lo to hi leaves free, the lowest of equal runs. The last
// page keeps the driver away from the start of the range, where tunes keep
// work data. The SID file
// format has a player work this range out for a tune whose header gives no
// relocation range (startPage 0).
func largestFree(lo, hi int) (uint16, bool) {
	best, bestLen, start, n := 0, 0, 0, 0
	for p := 0x04; p <= 0x100; p++ {
		if p < 0x100 && driverPage(p) && (hi <= p<<8 || lo >= (p+1)<<8) {
			if n == 0 {
				start = p
			}
			n++
			continue
		}
		if n > bestLen {
			best, bestLen = start, n
		}
		n = 0
	}
	return uint16((best + bestLen - 1) << 8), bestLen > 0
}

// ROMFor returns the ROM set a tune runs on. RSID tunes expect a real C64
// with its KERNAL and BASIC, so they get the original ROMs. PSID tunes get
// the stubs: they run under the bank rules of the PSID format.
func ROMFor(f *psid.File) ROMSet {
	if f.RSID {
		return ROMOriginal
	}
	return ROMStub
}

// ErrNeedROM means a tune that runs BASIC was given a machine with the stub ROMs.
var ErrNeedROM = errors.New("c64: BASIC needs the original ROMs")

// Zero page and system locations used to start a BASIC program.
const (
	zpTXTTAB  = 0x2b   // start of BASIC text
	zpVARTAB  = 0x2d   // start of variables
	zpARYTAB  = 0x2f   // start of arrays
	zpSTREND  = 0x31   // end of arrays
	zpEAL     = 0xae   // end address of the last LOAD
	zpKeyCnt  = 0xc6   // keyboard buffer length
	addrKeys  = 0x0277 // keyboard buffer
	addrSAREG = 0x030c // A register of SYS
)

// startBASIC puts the BASIC program of an RSID tune in memory the way a
// LOAD from a drive leaves it, selects the subtune in the SYS A register
// ($030C, as the SID file format says) and types RUN. The machine must be at
// the READY prompt.
func startBASIC(m *Machine, f *psid.File, song int) {
	ram := &m.cpu.RAM
	copy(ram[f.LoadAddress:], f.Body)
	end := uint16(int(f.LoadAddress) + len(f.Body))
	put := func(zp int, v uint16) { ram[zp], ram[zp+1] = byte(v), byte(v>>8) }
	put(zpTXTTAB, f.LoadAddress)
	put(zpVARTAB, end)
	put(zpARYTAB, end)
	put(zpSTREND, end)
	put(zpEAL, end)
	ram[addrSAREG] = byte(song - 1)
	copy(ram[addrKeys:], "RUN\r")
	ram[zpKeyCnt] = 4
	m.cpu.P &^= mos6510.FlagI
}

// bankFor returns the processor port value a PSID routine runs under, from
// where the routine lives (the PSID bank switching rules).
func bankFor(addr uint16) byte {
	switch {
	case addr == 0, addr < 0xa000:
		return 0x37
	case addr < 0xd000:
		return 0x36
	case addr >= 0xe000:
		return 0x35
	}
	return 0x34
}

// installRAMHandlers copies the interrupt entry code and the hardware vectors
// of the KERNAL into the RAM below it, so that a PSID tune that banks the
// KERNAL out ($01 = $35 or $34) still takes its interrupts: through $FFFE to
// $FF48 and ($0314), through $FFFA to $FE43 and ($0318), and back through
// $EA31, $EA81 and $FEBC. Bytes in the load range of the tune stay the
// tune's.
func installRAMHandlers(ram *[65536]byte, f *psid.File) {
	lo, hi := int(f.LoadAddress), int(f.LoadAddress)+len(f.Body)
	for _, s := range ramHandlerSegs() {
		a := int(s.addr)
		if a+len(s.code) <= lo || a >= hi {
			copy(ram[a:], s.code)
		}
	}
}

// StartTune loads the tune, runs init for the subtune song (counted from 1)
// and starts the play interrupt. The machine must have been built with
// Config.Stub set to [DriverBase] of f. Init may run for at most initLimit
// cycles before it counts as the main program of the tune.
//
// PSID: the interrupt code of the KERNAL is copied to the RAM below it
// outside the load range, and init runs through Machine.Call under the bank
// of its address with interrupts disabled. Then the "JMP *" the machine
// idles in is written again, and the IRQ vector at $0314 points to a stub
// that calls play under its bank, puts back the $01 it found and ends like
// the KERNAL handler at $EA31. A vertical blank tune gets CIA 1 timer A set to one
// frame with its interrupt unmasked; a CIA tune keeps the timer the init
// routine left. A tune without a play address installs its own interrupt in
// init, and so does one whose init changes $0314: play is not called then.
//
// RSID: the machine is left to run after init, with real interrupts. A tune
// with the C64BASIC flag is loaded like a BASIC program and started with RUN
// instead; it needs [ROMOriginal].
func StartTune(m *Machine, f *psid.File, song int, initLimit uint64) error {
	base := m.stub
	c := m.cpu
	ram := &c.RAM
	if f.RSID && f.C64BASIC {
		if m.cfg.ROM != ROMOriginal {
			return ErrNeedROM
		}
		startBASIC(m, f, song)
		return nil
	}
	copy(ram[f.LoadAddress:], f.Body)
	if !f.RSID {
		installRAMHandlers(ram, f)
		// The VIC registers the KERNAL reset leaves: 25 rows with the
		// screen on, 40 columns, screen at $0400 and the upper case set
		// (C64 Programmer's Reference Guide, memory map). Tunes poll
		// $D011, as El Joe does for $9B at raster line 256.
		m.Write(0xd011, 0x1b)
		m.Write(0xd016, 0x08)
		m.Write(0xd018, 0x14)
		// Full volume (C: the format says nothing). A black-box run of
		// libsidplayfp 3.1.2 starts a PSID tune that way (W): a tone gated
		// without a write to $D418 is heard there. El Joe never writes
		// $D418.
		m.Write(0xd418, 0x0f)
	}

	initAddr := f.InitAddress
	if initAddr == 0 {
		initAddr = f.LoadAddress
	}
	call := initAddr
	if !f.RSID {
		// Init runs with interrupts disabled until it enables them
		// itself, as in the reference players.
		c.P |= mos6510.FlagI
		if bank := bankFor(initAddr); bank != 0x37 {
			w := base + offInit
			copy(ram[w:], []byte{
				0x48,       // PHA
				0xa9, bank, // LDA #bank
				0x85, 0x01, // STA $01
				0x68,                                      // PLA
				0x20, byte(initAddr), byte(initAddr >> 8), // JSR init
				0x60, // RTS: $01 stays as init leaves it
			})
			call = w
		}
	} else {
		c.P &^= mos6510.FlagI
	}
	irqVec := [2]byte{ram[0x314], ram[0x315]}
	_, initErr := m.Call(call, byte(song-1), initLimit)
	if errors.Is(initErr, ErrJam) {
		return fmt.Errorf("init routine jammed the CPU at $%04X", c.PC)
	}
	if !f.RSID {
		// Init may have written over the "JMP *" the main loop runs in.
		trap := base + 3
		ram[trap], ram[trap+1], ram[trap+2] = 0x4c, byte(trap), byte(trap>>8)
	}
	// A tune whose init points $0314 at its own handler keeps it, and play
	// is not called, as in a black-box run of libsidplayfp 3.1.2 (W). Song 1 of
	// Blood'n'Guts installs its player that way, and its play address leads
	// to that handler, which ends with RTI.
	ownIRQ := ram[0x314] != irqVec[0] || ram[0x315] != irqVec[1]
	if !f.RSID && f.PlayAddress != 0 && !ownIRQ {
		// The driver takes the interrupts from here on, so the main loop
		// runs with $37 whatever init left, as in a black-box run of
		// libsidplayfp 3.1.2 (W). Street Gang leaves $35 after copying data
		// over the hardware vectors in the RAM under the KERNAL. A tune
		// without a play address keeps the $01 of its init: MicroProse
		// Soccer's own interrupt calls its player under the BASIC ROM.
		if initErr == nil {
			w := base + offInit
			copy(ram[w:], []byte{0xa9, 0x37, 0x85, 0x01, 0x60}) // LDA #$37; STA $01; RTS
			if _, err := m.Call(w, 0, 100); err != nil {
				return fmt.Errorf("driver bank reset: %w", err)
			}
		}
		play := f.PlayAddress
		w := base + offPlay
		// The bank of play is written on every call, and the $01 of the
		// interrupted code comes back after it, whatever play leaves. CIA 1
		// is acknowledged with I/O banked in: a tune whose init leaves $01
		// at $30, as Wanderer does, would otherwise read RAM there and take
		// the interrupt again at once.
		// The stub ends like the KERNAL handler at $EA31 but in its own
		// page, which works when a tune with the KERNAL banked out has
		// put its own code below it.
		copy(ram[w:], []byte{
			0xa5, 0x01, // LDA $01
			0x48,                // PHA
			0xa9, bankFor(play), // LDA #bank
			0x85, 0x01, // STA $01
			0x20, byte(play), byte(play >> 8), // JSR play
			0xa9, 0x35, // LDA #$35: I/O in
			0x85, 0x01, // STA $01
			0xad, 0x0d, 0xdc, // LDA $DC0D: acknowledge CIA 1
			0x68,       // PLA
			0x85, 0x01, // STA $01
			0x68, 0xa8, // PLA; TAY
			0x68, 0xaa, // PLA; TAX
			0x68, // PLA
			0x40, // RTI
		})
		ram[0x314], ram[0x315] = byte(w), byte(w>>8)
		if t, _ := f.Timing(song); t == psid.TimingVBlank {
			// The driver programs CIA 1 whatever $01 init left: Wanderer
			// leaves $30, which hides I/O from the CPU.
			io := m.ioVisible
			m.ioVisible = true
			defer func() { m.ioVisible = io }()
			period := m.FrameCycles() - 1
			m.Write(0xdc0e, 0x00)
			m.Write(0xdc04, byte(period))
			m.Write(0xdc05, byte(period>>8))
			m.Write(0xdc0e, 0x11)
			// Timer A interrupts on, in case init masked them.
			m.Write(0xdc0d, 0x81)
		}
	}
	if !f.RSID {
		// The driver's play interrupt needs I clear. An RSID tune began
		// init with interrupts on, and an init still running as its main
		// program after the limit keeps the flag it set: one in the middle
		// of SEI code would take an interrupt it has not prepared for.
		c.P &^= mos6510.FlagI
	}
	return nil
}
