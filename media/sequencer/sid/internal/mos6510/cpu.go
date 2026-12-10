// Package mos6510 emulates the NMOS 6502 core of the MOS 6510 with its
// documented and undocumented opcodes, decimal mode, interrupt timing, RDY
// stalls and the 6510 I/O port, cycle by cycle on the bus.
//
// Every bus cycle, including the dummy reads and writes of the NMOS core,
// happens at its own cycle number. Pages not marked in [CPU.IO] are plain RAM
// and take a fast path; accesses to marked pages go to the [Bus] with
// [CPU.Cycles] holding the cycle of that access.
package mos6510

// Status flag bits.
const (
	FlagC byte = 1 << iota // Carry
	FlagZ                  // Zero
	FlagI                  // Interrupt disable
	FlagD                  // Decimal mode
	FlagB                  // Break, only in the pushed copy
	FlagU                  // Unused, always set in the pushed copy
	FlagV                  // Overflow
	FlagN                  // Negative
)

// Interrupt vectors.
const (
	VectorNMI   uint16 = 0xfffa
	VectorReset uint16 = 0xfffc
	VectorIRQ   uint16 = 0xfffe
)

// Bus receives the accesses to pages marked in [CPU.IO] and the scheduled
// events of the machine around the CPU.
type Bus interface {
	// Read returns the byte at addr during cycle CPU.Cycles.
	Read(addr uint16) byte

	// Write stores v at addr during cycle CPU.Cycles.
	Write(addr uint16, v byte)

	// Event runs when CPU.Cycles reaches CPU.NextEvent, before the access of
	// that cycle. It may change the IRQ, NMI and RDY lines and must move
	// CPU.NextEvent forward.
	Event(c *CPU)
}

// Model holds the chip-dependent behavior of one CPU.
type Model struct {
	// ANEMagic and LXAMagic are the constants ORed into A by the unstable
	// ANE ($8B) and LXA ($AB) opcodes. They differ between chips.
	ANEMagic, LXAMagic byte

	// Port enables the 6510 I/O port at $00 (direction) and $01 (data).
	// Without it the core is a plain 6502, as the SingleStepTests expect.
	Port bool

	// PortDecay is the number of cycles a floating input bit of the port,
	// last driven as an output, keeps its value before it reads as 0.
	PortDecay uint64
}

// CPU is one 6510.
type CPU struct {
	A, X, Y, S, P byte
	PC            uint16

	// Cycles counts bus cycles since power-on, including stalled ones.
	Cycles uint64

	// NextEvent is the cycle at which Bus.Event runs next.
	NextEvent uint64

	// RAM backs every page not marked in IO.
	RAM [65536]byte

	// IO marks the pages whose accesses go to the Bus.
	IO [256]bool

	// Jammed is set by a JAM opcode. Only Reset clears it.
	Jammed bool

	Model Model

	bus Bus

	// Interrupt and RDY lines; see SetIRQ, SetNMI and SetRDY.
	irq     uint32
	nmi     bool
	nmiEdge bool
	rdy     bool

	// pending is set by the poll before an instruction's last cycle and
	// means an interrupt sequence runs at the next boundary. stalled is set
	// when the last read cycle was held by RDY.
	pending, stalled bool
	pollAt           uint64 // cycle of the last poll; a read in it is an instruction's last cycle

	// 6510 port state.
	portDir, portData byte
	portFloat         [8]uint64 // cycle at which each floating bit decays
	portBits          byte      // last driven value of the floating bits

	// OnPort, when set, receives the port's output lines after each write to
	// $00 or $01: bits set in the direction register drive the data bits,
	// and the others read as their pull-ups.
	OnPort func(lines byte)
}

// New returns a CPU attached to bus. Call Reset before running it.
func New(bus Bus, model Model) *CPU {
	return &CPU{bus: bus, Model: model, NextEvent: ^uint64(0)}
}

// CopyState makes the CPU a copy of o: registers, RAM, port, lines and
// counters. The bus and the OnPort hook of c stay.
func (c *CPU) CopyState(o *CPU) {
	bus, onPort := c.bus, c.OnPort
	*c = *o
	c.bus, c.OnPort = bus, onPort
}

// SetIRQ asserts or releases the IRQ line for one source. The line is low
// while any source asserts it. source is a bit from 0 to 31.
func (c *CPU) SetIRQ(source uint, asserted bool) {
	if asserted {
		c.irq |= 1 << source
	} else {
		c.irq &^= 1 << source
	}
}

// SetNMI drives the NMI line. The CPU latches a falling edge.
func (c *CPU) SetNMI(asserted bool) {
	if asserted && !c.nmi {
		c.nmiEdge = true
	}
	c.nmi = asserted
}

// SetRDY pulls RDY low (stall) or releases it. A low RDY stops the CPU at its
// next read cycle; write cycles still complete, so up to three consecutive
// writes pass.
func (c *CPU) SetRDY(low bool) { c.rdy = low }

// Reset runs the reset sequence: seven cycles with three dummy stack reads,
// then the PC from VectorReset, with I set.
func (c *CPU) Reset() {
	c.Jammed = false
	c.pending = false
	c.nmiEdge = false
	c.portDir, c.portData, c.portBits = 0, 0, 0
	c.portFloat = [8]uint64{}
	c.read(c.PC)
	c.read(c.PC)
	for range 3 {
		c.read(0x100 | uint16(c.S))
		c.S--
	}
	c.P |= FlagI
	lo := c.read(VectorReset)
	c.PC = uint16(c.read(VectorReset+1))<<8 | uint16(lo)
}

// Step runs one instruction, or one interrupt sequence when an interrupt is
// pending at the instruction boundary. A jammed CPU only burns cycles.
func (c *CPU) Step() {
	if c.Jammed {
		c.read(0xffff)
		return
	}
	if c.pending {
		c.read(c.PC)
		c.read(c.PC)
		c.vector(0)
		return
	}
	op := c.read(c.PC)
	c.PC++
	c.exec(op)
}

// poll samples the interrupt lines. It runs before the last cycle of an
// instruction, which is the end of the second-to-last cycle. I is sampled
// as it stands, so a change made by the last cycle takes effect one
// instruction later.
func (c *CPU) poll() {
	c.pollAt = c.Cycles
	c.pending = c.irq != 0 && c.P&FlagI == 0 || c.nmiEdge
}

// vector runs the push and vector cycles of BRK (b is FlagB), IRQ and NMI.
// A latched NMI edge seen before the vector fetch takes the vector over; the
// pushed B still reflects the original source.
func (c *CPU) vector(b byte) {
	c.push(byte(c.PC >> 8))
	c.push(byte(c.PC))
	c.push(c.P&^FlagB | FlagU | b)
	v := VectorIRQ
	if c.nmiEdge {
		v = VectorNMI
		c.nmiEdge = false
	}
	lo := c.read(v)
	c.P |= FlagI
	c.PC = uint16(c.read(v+1))<<8 | uint16(lo)
	c.pending = false
}

// RunUntil steps until Cycles reaches at least cycle. It may stop up to one
// instruction past it.
func (c *CPU) RunUntil(cycle uint64) {
	for c.Cycles < cycle {
		c.Step()
	}
}

// RunIdle is RunUntil, but runs an idle loop "JMP *" in bulk up to the next
// event, with the same result as stepping it (see SkipIdle).
func (c *CPU) RunIdle(cycle uint64) {
	for c.Cycles < cycle {
		if c.RAM[c.PC] == 0x4c && c.SkipIdle(cycle) {
			continue
		}
		c.Step()
	}
}

// SkipPasses advances over whole passes of a loop of n cycles that has no
// effect on the bus, up to cycle or the next event, and returns the number
// of passes. The caller applies the register and RAM effects of the passes.
// The rules are those of SkipIdle: no interrupt sequence is pending, the
// poll finds nothing, RDY is high, the CPU is not jammed, and the last cycle
// of every skipped pass comes before NextEvent. Interrupt lines change only
// at events, so stepping the passes would give the same result.
func (c *CPU) SkipPasses(cycle, n uint64) uint64 {
	if c.Jammed || c.pending || c.rdy || c.nmiEdge || c.irq != 0 && c.P&FlagI == 0 {
		return 0
	}
	if c.NextEvent < n || cycle == 0 {
		return 0
	}
	// Pass i starts at Cycles+n*i, before cycle, and its last cycle starts
	// at Cycles+n*i+n-1, before NextEvent.
	end := min(cycle-1, c.NextEvent-n)
	if end < c.Cycles {
		return 0
	}
	k := (end-c.Cycles)/n + 1
	c.Cycles += n * k
	return k
}

// SkipIdle runs the "JMP *" at PC as many times as it would run, with no bus
// effect, before cycle or the next event. Each pass reads the opcode and the
// two operand bytes from RAM in three cycles and polls the interrupt lines
// before the third. It skips passes only when all of these hold:
//
//   - PC holds "JMP PC" in RAM: no IO page and not the port at $00-$01.
//   - No interrupt sequence is pending and the CPU is not jammed.
//   - The poll finds nothing: IRQ is released or I is set, and no NMI edge
//     is latched.
//   - RDY is high.
//   - The third read of each skipped pass comes before NextEvent.
//
// The lines change only at events, so stepping would give the same result.
// It reports whether it skipped any.
func (c *CPU) SkipIdle(cycle uint64) bool {
	p := c.PC
	if p < 2 || p > 0xfffd || c.IO[p>>8] || c.IO[(p+2)>>8] ||
		uint16(c.RAM[p+1])|uint16(c.RAM[p+2])<<8 != p {
		return false
	}
	if c.Jammed || c.pending || c.rdy || c.nmiEdge || c.irq != 0 && c.P&FlagI == 0 {
		return false
	}
	// Passes start at Cycles+3i; pass i is skipped if it starts before cycle
	// and its third read, at Cycles+3i+2, is before NextEvent.
	end := min(cycle-1, c.NextEvent-3)
	if c.NextEvent < 3 || end < c.Cycles {
		return false
	}
	c.Cycles += 3 * ((end-c.Cycles)/3 + 1)
	return true
}
