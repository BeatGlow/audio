// Package c64 glues a 6510 CPU, two CIAs and the VIC-II timing into a C64
// that is just complete enough for cycle-exact SID music playback. It has no
// video output, keyboard, tape or serial bus.
//
// The [Machine] is the CPU's bus. Chips are lazy: they catch up to the CPU
// cycle on each access and on each scheduled event, so idle cycles cost
// nothing. Each chip keeps its own next event cycle. When it comes, or when
// an access may have changed the chip's schedule, that chip's lines (IRQ
// from CIA1 and VIC, NMI from CIA2, RDY from the VIC BA) and its next event
// are recomputed. Reads without side effects and CIA port writes skip this.
//
// # Memory map
//
// The 6510 port lines LORAM (bit 0), HIRAM (bit 1) and CHAREN (bit 2) select
// the standard PLA configuration with no cartridge (EXROM and GAME high):
//
//	BASIC ROM  $A000-$BFFF  LORAM and HIRAM
//	KERNAL ROM $E000-$FFFF  HIRAM
//	I/O        $D000-$DFFF  (LORAM or HIRAM) and CHAREN
//	char ROM   $D000-$DFFF  (LORAM or HIRAM) and not CHAREN
//
// Config.ROM chooses what the ROM areas hold: small stubs ([ROMStub]) or the
// original Commodore images ([ROMOriginal]), which the machine boots through
// the KERNAL reset vector up to the BASIC READY prompt. The caller supplies
// those images in Config.Images; the package does not ship them.
//
// Anything else is RAM. Writes to a ROM area always land in the RAM below.
// Only pages that need the bus are marked in CPU.IO; the rest stay on the
// CPU RAM fast path.
//
// # I/O
//
//	$D000-$D3FF VIC-II, 64 registers, mirrored every 64 bytes
//	$D400-$D7FF SID, 32 registers, mirrored every 32 bytes
//	$D800-$DBFF colour RAM, 4 bits wide; the upper nibble reads as 1s
//	            (open bus, undefined on real hardware)
//	$DC00-$DCFF CIA1, mirrored every 16 bytes, drives IRQ
//	$DD00-$DDFF CIA2, mirrored every 16 bytes, drives NMI
//	$DE00-$DFFF open bus: reads $FF, writes are ignored
//
// Extra SIDs (PSID v3 and v4) sit at 32-byte slots in $D420-$D7E0 or
// $DE00-$DFE0 and take priority over the default mirror.
//
// A cartridge device ([Config.IO2]) takes the whole I/O 2 page $DF00-$DFFF,
// such as the FM Sound Expander of a PSID v5 tune with the FM OPL flag. Its
// IRQ output drives the CPU IRQ line beside CIA1 and the VIC.
package c64

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6526"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/vic"
)

// Standard selects the video standard and with it the clocks.
type Standard int

// Video standards.
const (
	PAL  Standard = iota // 985248 Hz, VIC 6569, TOD 50 Hz
	NTSC                 // 1022727 Hz, VIC 6567R8, TOD 60 Hz
)

// Clock rates in Hz.
const (
	ClockPAL  = 985248
	ClockNTSC = 1022727
)

// Clock returns the CPU clock of the standard in Hz.
func (s Standard) Clock() uint64 {
	if s == NTSC {
		return ClockNTSC
	}
	return ClockPAL
}

// TuneStandard returns the video standard of a tune: NTSC when its header
// says NTSC only, else PAL.
func TuneStandard(f *psid.File) Standard {
	if f.Clock == psid.ClockNTSC {
		return NTSC
	}
	return PAL
}

// CIAModel selects the CIA revision.
type CIAModel int

// CIA revisions. CIADefault follows the standard: the old 6526 on PAL and the
// 6526A on NTSC.
const (
	CIADefault CIAModel = iota
	CIAOld
	CIANew
)

// PortDecay is the default number of cycles a floating bit of the 6510 port
// keeps its value. No published figure was found. The value is an order of
// magnitude of the few hundred milliseconds that hardware observations
// report for bits 6 and 7: 350000 cycles, about 355 ms at the PAL clock.
const PortDecay = 350000

// DefaultCPUModel returns the CPU model used when Config.CPU is nil: ANE and
// LXA magic $EE, the port on.
func DefaultCPUModel() mos6510.Model {
	return mos6510.Model{ANEMagic: 0xee, LXAMagic: 0xee, Port: true, PortDecay: PortDecay}
}

// SID is the interface of a sound chip on the bus. cycle is the CPU cycle of
// the access.
type SID interface {
	Read(reg byte, cycle uint64) byte
	Write(reg byte, v byte, cycle uint64)
}

// IO2Device is a cartridge device decoding the I/O 2 page $DF00-$DFFF. off
// is the address within the page and cycle the CPU cycle of the access.
type IO2Device interface {
	Read(off byte, cycle uint64) byte
	Write(off byte, v byte, cycle uint64)
	// IRQ reports the IRQ output at cycle.
	IRQ(cycle uint64) bool
	// NextEvent returns the first cycle after cycle at which the IRQ
	// output may change without an access, or ^uint64(0) for none.
	NextEvent(cycle uint64) uint64
}

// SIDMap places an extra SID. Addr is the base address, a multiple of $20 in
// $D420-$D7E0 or $DE00-$DFE0.
type SIDMap struct {
	Addr uint16
	SID  SID
}

// Config describes a machine.
type Config struct {
	Standard Standard
	CIA      CIAModel

	// CPU overrides the CPU model. Nil means [DefaultCPUModel].
	CPU *mos6510.Model

	// SID is the SID at $D400. Nil installs a [RecordSID].
	SID SID

	// Extra lists more SIDs. New panics on an invalid address.
	Extra []SIDMap

	// IO2 is a device that takes the page $DF00-$DFFF, or nil. New panics
	// when an extra SID is mapped there too.
	IO2 IO2Device

	// ROM selects the ROM images. The zero value is [ROMStub].
	ROM ROMSet

	// Stub is the address of the 6 byte trap area [Machine.Call] uses.
	// Zero means $0334, in the free area below the tape buffer.
	Stub uint16

	// Images are the ROM images for [ROMOriginal]; New panics without
	// them. Check them with [ROMImages.Check] first.
	Images *ROMImages

	// StepKeyWait runs the KERNAL keyboard wait loop at the READY prompt
	// instruction by instruction instead of skipping it, for benchmarks.
	StepKeyWait bool
}

// DefaultStub is the default Call stub address ($0334-$0339, unused RAM).
const DefaultStub = 0x0334

// IRQ source bits on the CPU.
const (
	irqCIA1 = 0
	irqVIC  = 1
	irqIO2  = 2
)

// Errors returned by Call.
var (
	ErrLimit = errors.New("c64: cycle limit exceeded")
	ErrJam   = errors.New("c64: CPU jammed")
)

// Machine is a C64.
type Machine struct {
	cpu        *mos6510.CPU
	cia1, cia2 *mos6526.Chip
	vic        *vic.Chip
	cfg        Config
	sid        SID
	slots      [96]SID // 32-byte slots of $D400-$DFFF
	stub       uint16

	colour [1024]byte
	basic  [8192]byte
	kernal [8192]byte
	char   [4096]byte

	ioVisible, charVisible bool

	// Cached next event cycle of each chip. A chip is only brought up to
	// date when its own event comes or it is accessed.
	ev1, ev2, evVIC, evIO2 uint64
}

// New returns a reset machine: the KERNAL stub reset routine has run, the
// port is at $2F/$37 and CIA1 timer A runs at the system rate.
func New(cfg Config) *Machine {
	m := &Machine{cfg: cfg, stub: cfg.Stub}
	if m.stub == 0 {
		m.stub = DefaultStub
	}
	clock, vm, hz := uint64(ClockPAL), vic.PAL6569, 50
	ciaModel := mos6526.MOS6526
	if cfg.Standard == NTSC {
		clock, vm, hz = ClockNTSC, vic.NTSC6567R8, 60
		ciaModel = mos6526.MOS6526A
	}
	switch cfg.CIA {
	case CIAOld:
		ciaModel = mos6526.MOS6526
	case CIANew:
		ciaModel = mos6526.MOS6526A
	}
	m.cia1 = mos6526.New(ciaModel, clock)
	m.cia2 = mos6526.New(ciaModel, clock)
	m.cia1.SetTOD(hz)
	m.cia2.SetTOD(hz)
	m.vic = vic.New(vm)

	m.sid = cfg.SID
	if m.sid == nil {
		m.sid = &RecordSID{}
	}
	for i := 0; i < 32; i++ {
		m.slots[i] = m.sid
	}
	for _, e := range cfg.Extra {
		i := int(e.Addr) - 0xd400
		ok := e.Addr&0x1f == 0 && e.SID != nil &&
			(e.Addr >= 0xd420 && e.Addr <= 0xd7e0 || e.Addr >= 0xde00 && e.Addr <= 0xdfe0)
		if !ok {
			panic(fmt.Sprintf("c64: invalid extra SID at $%04X", e.Addr))
		}
		if cfg.IO2 != nil && e.Addr >= 0xdf00 {
			panic(fmt.Sprintf("c64: extra SID at $%04X in the I/O 2 device page", e.Addr))
		}
		m.slots[i>>5] = e.SID
	}
	m.evIO2 = ^uint64(0)

	model := DefaultCPUModel()
	if cfg.CPU != nil {
		model = *cfg.CPU
	}
	m.cpu = mos6510.New(m, model)
	m.cpu.OnPort = m.banking
	buildROMs(m, cfg)
	m.banking(0xff) // DDR is 0 at reset: all inputs read high
	key := resetKey{cfg.Standard, cfg.CIA, model}
	if cfg.ROM == ROMOriginal {
		if st := cachedReset(key); st != nil {
			m.restore(st)
			return m
		}
	}
	m.reset()
	if cfg.ROM == ROMOriginal {
		storeReset(key, m.capture())
	}
	return m
}

// reset resets the CPU and runs the KERNAL reset up to its wait loop: the
// stub's, or the BASIC READY prompt waiting for input.
func (m *Machine) reset() {
	m.cpu.Reset()
	m.sync(m.cpu)
	waitPC, limit := uint16(resetLoop), uint64(10000)
	if m.cfg.ROM == ROMOriginal {
		waitPC, limit = readyLoop, readyLimit
	}
	for m.cpu.PC != waitPC {
		m.cpu.Step()
		if m.cpu.Jammed || m.cpu.Cycles > limit {
			panic(fmt.Sprintf("c64: reset routine did not finish: PC=$%04X cycles=%d", m.cpu.PC, m.cpu.Cycles))
		}
	}
}

// CPU returns the CPU.
func (m *Machine) CPU() *mos6510.CPU { return m.cpu }

// CIA1 returns the CIA at $DC00, which drives IRQ. The machine does not see
// changes made through CIA1, CIA2 or VIC until the chip's next event or
// I/O access.
func (m *Machine) CIA1() *mos6526.Chip { return m.cia1 }

// CIA2 returns the CIA at $DD00, which drives NMI.
func (m *Machine) CIA2() *mos6526.Chip { return m.cia2 }

// VIC returns the VIC-II timing chip.
func (m *Machine) VIC() *vic.Chip { return m.vic }

// SID returns the SID at $D400.
func (m *Machine) SID() SID { return m.sid }

// RAM returns the 64 KB of RAM, as the CPU sees it with no ROM mapped.
func (m *Machine) RAM() *[65536]byte { return &m.cpu.RAM }

// Config returns the configuration the machine was built with.
func (m *Machine) Config() Config { return m.cfg }

// Clock returns the CPU clock in Hz.
func (m *Machine) Clock() uint64 { return m.cfg.Standard.Clock() }

// FrameCycles returns the length of one video frame in cycles.
func (m *Machine) FrameCycles() uint64 { return uint64(m.vic.Model().FrameCycles()) }

// Run runs the CPU until its cycle counter reaches until. It may stop one
// instruction late. An idle loop "JMP *" costs one call per event. With the
// original ROMs the KERNAL keyboard wait loop that BASIC sits in at the READY
// prompt is skipped the same way.
func (m *Machine) Run(until uint64) {
	if m.cfg.ROM != ROMOriginal {
		m.cpu.RunIdle(until)
		return
	}
	c := m.cpu
	for c.Cycles < until {
		switch {
		case c.RAM[c.PC] == 0x4c && c.SkipIdle(until):
			continue
		case c.PC == readyLoop && !m.cfg.StepKeyWait && m.skipKeyWait(until):
			continue
		}
		c.Step()
	}
}

// keyWaitCycles is the length of the keyboard wait loop of the KERNAL:
//
//	$E5CD LDA $C6       3 cycles, the keyboard buffer length
//	$E5CF STA $CC       3, cursor blink off
//	$E5D1 STA $0292     4, scroll flag
//	$E5D4 BEQ $E5CD     3, taken while the buffer is empty
const keyWaitCycles = 13

// skipKeyWait runs the keyboard wait loop in bulk while the keyboard buffer
// stays empty. Each pass leaves A = 0, the zero flag set, and zero in $CC and
// $0292, so the result is that of stepping it. It reports whether it skipped
// any pass. It does nothing unless the KERNAL is mapped and unmodified.
func (m *Machine) skipKeyWait(until uint64) bool {
	c := m.cpu
	if !c.IO[readyLoop>>8] || c.RAM[0xc6] != 0 {
		return false
	}
	if m.kernal[readyLoop-0xe000] != 0xa5 { // not the original loop
		return false
	}
	if c.SkipPasses(until, keyWaitCycles) == 0 {
		return false
	}
	c.A = 0
	c.P = c.P&^mos6510.FlagN | mos6510.FlagZ
	c.RAM[0xcc], c.RAM[0x0292] = 0, 0
	return true
}

// Call runs the subroutine at addr with A set to a (X and Y are 0) through a
// JSR stub, and returns the cycles it took when it returns to the trap. The
// stub is "JSR addr; JMP *" in the 6 bytes at Config.Stub (default $0334).
// Call takes over PC and the stack pointer ($FF), dropping any running
// handler, but leaves the flags: interrupts keep running during the call.
// It returns ErrLimit when more than limit cycles pass and ErrJam when the
// CPU jams.
func (m *Machine) Call(addr uint16, a byte, limit uint64) (uint64, error) {
	c, s := m.cpu, m.stub
	trap := s + 3
	ram := &c.RAM
	ram[s], ram[s+1], ram[s+2] = 0x20, byte(addr), byte(addr>>8)
	ram[trap], ram[trap+1], ram[trap+2] = 0x4c, byte(trap), byte(trap>>8)
	c.A, c.X, c.Y, c.S, c.PC = a, 0, 0, 0xff, s
	start := c.Cycles
	for c.PC != trap {
		if c.Jammed {
			return c.Cycles - start, ErrJam
		}
		if c.Cycles-start > limit {
			return c.Cycles - start, ErrLimit
		}
		c.Step()
	}
	return c.Cycles - start, nil
}

// banking applies the port lines to the page routing.
func (m *Machine) banking(lines byte) {
	loram, hiram, charen := lines&1 != 0, lines&2 != 0, lines&4 != 0
	d := loram || hiram
	m.ioVisible = d && charen
	m.charVisible = d && !charen
	io := &m.cpu.IO
	for p := 0xa0; p < 0xc0; p++ {
		io[p] = loram && hiram
	}
	for p := 0xd0; p < 0xe0; p++ {
		io[p] = d
	}
	for p := 0xe0; p < 0x100; p++ {
		io[p] = hiram
	}
}

// Read implements [mos6510.Bus].
func (m *Machine) Read(addr uint16) byte {
	c := m.cpu
	cy := c.Cycles
	switch {
	case addr < 0xc000:
		return m.basic[addr-0xa000]
	case addr >= 0xe000:
		return m.kernal[addr-0xe000]
	case !m.ioVisible:
		return m.char[addr-0xd000]
	}
	var v byte
	switch addr >> 8 {
	case 0xd0, 0xd1, 0xd2, 0xd3:
		return m.vic.Read(byte(addr&63), cy)
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xde, 0xdf:
		if addr >= 0xdf00 && m.cfg.IO2 != nil {
			v = m.cfg.IO2.Read(byte(addr), cy)
			m.syncIO2(c, cy)
			m.schedule(c)
			return v
		}
		s := m.slots[(addr-0xd400)>>5]
		if s == nil {
			return 0xff
		}
		return s.Read(byte(addr&31), cy)
	case 0xd8, 0xd9, 0xda, 0xdb:
		return m.colour[addr&0x3ff] | 0xf0
	case 0xdc:
		v = m.cia1.Read(byte(addr&15), cy)
		if addr&15 == ciaICR {
			m.syncCIA1(c, cy)
			m.schedule(c)
		}
	default:
		v = m.cia2.Read(byte(addr&15), cy)
		if addr&15 == ciaICR {
			m.syncCIA2(c, cy)
			m.schedule(c)
		}
	}
	return v
}

// Write implements [mos6510.Bus].
func (m *Machine) Write(addr uint16, v byte) {
	c := m.cpu
	cy := c.Cycles
	switch {
	case addr < 0xc000, addr >= 0xe000, !m.ioVisible:
		c.RAM[addr] = v
		return
	}
	switch addr >> 8 {
	case 0xd0, 0xd1, 0xd2, 0xd3:
		m.vic.Write(byte(addr&63), v, cy)
		if !vic.Scheduled(byte(addr)) {
			return
		}
		m.syncVIC(c, cy)
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xde, 0xdf:
		if addr >= 0xdf00 && m.cfg.IO2 != nil {
			m.cfg.IO2.Write(byte(addr), v, cy)
			m.syncIO2(c, cy)
			break
		}
		if s := m.slots[(addr-0xd400)>>5]; s != nil {
			s.Write(byte(addr&31), v, cy)
		}
		return
	case 0xd8, 0xd9, 0xda, 0xdb:
		m.colour[addr&0x3ff] = v & 0x0f
		return
	case 0xdc:
		m.cia1.Write(byte(addr&15), v, cy)
		if addr&15 < ciaPorts {
			return
		}
		m.syncCIA1(c, cy)
	default:
		m.cia2.Write(byte(addr&15), v, cy)
		if addr&15 < ciaPorts {
			return
		}
		m.syncCIA2(c, cy)
	}
	m.schedule(c)
}

// CIA registers that matter to the event schedule. Reads have no side
// effect on the IRQ output except the ICR read, and port writes (registers
// 0 to 3) have none at all.
const (
	ciaPorts = 4
	ciaICR   = 13
)

// Event implements [mos6510.Bus].
func (m *Machine) Event(c *mos6510.CPU) {
	cy := c.Cycles
	if cy >= m.ev1 {
		m.syncCIA1(c, cy)
	}
	if cy >= m.ev2 {
		m.syncCIA2(c, cy)
	}
	if cy >= m.evVIC {
		m.syncVIC(c, cy)
	}
	if cy >= m.evIO2 {
		m.syncIO2(c, cy)
	}
	m.schedule(c)
}

// sync brings every chip to the CPU cycle, updates the CPU lines and
// schedules the next event.
func (m *Machine) sync(c *mos6510.CPU) {
	cy := c.Cycles
	m.syncCIA1(c, cy)
	m.syncCIA2(c, cy)
	m.syncVIC(c, cy)
	if m.cfg.IO2 != nil {
		m.syncIO2(c, cy)
	}
	m.schedule(c)
}

// Each chip's lines can only change at its next event or on an access to it,
// so the per-chip sync runs only then. The chips are lazy and give the same
// state however their catch-up is split.

func (m *Machine) syncCIA1(c *mos6510.CPU, cy uint64) {
	m.ev1 = max(m.cia1.NextEvent(cy), cy+1)
	c.SetIRQ(irqCIA1, m.cia1.IRQ())
}

func (m *Machine) syncCIA2(c *mos6510.CPU, cy uint64) {
	m.ev2 = max(m.cia2.NextEvent(cy), cy+1)
	c.SetNMI(m.cia2.IRQ())
}

func (m *Machine) syncVIC(c *mos6510.CPU, cy uint64) {
	c.SetRDY(m.vic.BA(cy))
	c.SetIRQ(irqVIC, m.vic.IRQ())
	m.evVIC = max(m.vic.NextEvent(cy), cy+1)
}

func (m *Machine) syncIO2(c *mos6510.CPU, cy uint64) {
	d := m.cfg.IO2
	c.SetIRQ(irqIO2, d.IRQ(cy))
	m.evIO2 = max(d.NextEvent(cy), cy+1)
}

// schedule sets the CPU's next event to the earliest chip event.
func (m *Machine) schedule(c *mos6510.CPU) {
	c.NextEvent = min(m.ev1, m.ev2, m.evVIC, m.evIO2)
}

// RecordSID is the default SID stub. It records writes and reads as 0.
type RecordSID struct {
	Writes []SIDWrite
}

// SIDWrite is one recorded register write.
type SIDWrite struct {
	Cycle    uint64
	Reg, Val byte
}

// Read returns 0.
func (*RecordSID) Read(byte, uint64) byte { return 0 }

// Write records the write.
func (r *RecordSID) Write(reg, v byte, cycle uint64) {
	r.Writes = append(r.Writes, SIDWrite{cycle, reg, v})
}
