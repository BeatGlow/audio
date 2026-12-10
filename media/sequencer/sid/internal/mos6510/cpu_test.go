package mos6510

import (
	"fmt"
	"slices"
	"testing"
)

// access is one recorded bus access.
type access struct {
	cycle uint64
	addr  uint16
	val   byte
	write bool
}

// rig is a Bus with its own memory that records every access. With io set,
// every page is marked IO so that all accesses reach it.
type rig struct {
	mem   [65536]byte
	log   []access
	cpu   *CPU
	event func(c *CPU)
}

func newRig(model Model, io bool, at uint16, prog ...byte) *rig {
	r := &rig{}
	r.cpu = New(r, model)
	if io {
		for i := range r.cpu.IO {
			r.cpu.IO[i] = true
		}
	}
	copy(r.mem[at:], prog)
	copy(r.cpu.RAM[at:], prog)
	r.cpu.PC = at
	r.cpu.S = 0xfd
	return r
}

func (r *rig) Read(a uint16) byte {
	v := r.mem[a]
	r.log = append(r.log, access{r.cpu.Cycles, a, v, false})
	return v
}

func (r *rig) Write(a uint16, v byte) {
	r.mem[a] = v
	r.log = append(r.log, access{r.cpu.Cycles, a, v, true})
}

func (r *rig) Event(c *CPU) {
	if r.event == nil {
		c.NextEvent = ^uint64(0)
		return
	}
	r.event(c)
}

// at runs fn when the CPU reaches cycle n, before that cycle's access.
func (r *rig) at(n uint64, fn func(c *CPU)) {
	r.cpu.NextEvent = n
	r.event = func(c *CPU) {
		c.NextEvent = ^uint64(0)
		fn(c)
	}
}

func (r *rig) steps(n int) {
	for range n {
		r.cpu.Step()
	}
}

func (r *rig) trace() []string {
	out := make([]string, len(r.log))
	for i, a := range r.log {
		if a.write {
			out[i] = fmt.Sprintf("W%04X=%02X", a.addr, a.val)
		} else {
			out[i] = fmt.Sprintf("R%04X", a.addr)
		}
	}
	return out
}

func (r *rig) pushedPC() uint16 {
	return uint16(r.mem[0x1fd])<<8 | uint16(r.mem[0x1fc])
}

func (r *rig) setVectors() {
	r.mem[0xfffe], r.mem[0xffff] = 0x00, 0x04 // IRQ/BRK -> $0400
	r.mem[0xfffa], r.mem[0xfffb] = 0x00, 0x05 // NMI -> $0500
	r.mem[0xfffc], r.mem[0xfffd] = 0x00, 0x06 // reset -> $0600
}

// TestBusTrace checks the exact order of bus accesses per instruction.
// Expected sequences follow the cycle-by-cycle tables of the MCS6500
// programming manual and the 64doc "Cycles" listing: the dummy read of the
// uncorrected address on indexed access, the old-value write of RMW, the
// operand read after implied opcodes and the stack read before pulls. A
// regression here breaks bus-visible side effects (VIC/CIA/SID registers).
func TestBusTrace(t *testing.T) {
	tests := []struct {
		name  string
		at    uint16
		prog  []byte
		setup func(r *rig)
		want  []string
	}{
		{"LDA abs,X same page", 0x200, []byte{0xbd, 0x10, 0x03},
			func(r *rig) { r.cpu.X = 1 },
			[]string{"R0200", "R0201", "R0202", "R0311"}},
		{"LDA abs,X page cross reads wrong page first", 0x200, []byte{0xbd, 0xf0, 0x12},
			func(r *rig) { r.cpu.X = 0x20 },
			[]string{"R0200", "R0201", "R0202", "R1210", "R1310"}},
		{"STA abs,X always dummy-reads", 0x200, []byte{0x9d, 0x10, 0x03},
			func(r *rig) { r.cpu.X = 1; r.cpu.A = 0x5a },
			[]string{"R0200", "R0201", "R0202", "R0311", "W0311=5A"}},
		{"STA abs,Y page cross", 0x200, []byte{0x99, 0xf0, 0x12},
			func(r *rig) { r.cpu.Y = 0x20; r.cpu.A = 0x5a },
			[]string{"R0200", "R0201", "R0202", "R1210", "W1310=5A"}},
		{"LDA (zp),Y page cross", 0x200, []byte{0xb1, 0x40},
			func(r *rig) { r.mem[0x40], r.mem[0x41] = 0xf0, 0x12; r.cpu.Y = 0x20 },
			[]string{"R0200", "R0201", "R0040", "R0041", "R1210", "R1310"}},
		{"LDA (zp,X) pointer wraps in page zero", 0x200, []byte{0xa1, 0xfe},
			func(r *rig) { r.cpu.X = 1; r.mem[0xff], r.mem[0x00] = 0x34, 0x03 },
			[]string{"R0200", "R0201", "R00FE", "R00FF", "R0000", "R0334"}},
		{"LDA zp,X wraps in page zero", 0x200, []byte{0xb5, 0xf0},
			func(r *rig) { r.cpu.X = 0x20 },
			[]string{"R0200", "R0201", "R00F0", "R0010"}},
		{"INC zp writes old then new", 0x200, []byte{0xe6, 0x10},
			func(r *rig) { r.mem[0x10] = 0x41 },
			[]string{"R0200", "R0201", "R0010", "W0010=41", "W0010=42"}},
		{"ASL abs,X dummy read, RMW", 0x200, []byte{0x1e, 0x10, 0x03},
			func(r *rig) { r.cpu.X = 1; r.mem[0x311] = 0x81 },
			[]string{"R0200", "R0201", "R0202", "R0311", "R0311", "W0311=81", "W0311=02"}},
		{"SLO (zp),Y 8 cycles", 0x200, []byte{0x13, 0x40},
			func(r *rig) { r.mem[0x40], r.mem[0x41] = 0x00, 0x03; r.cpu.Y = 1; r.mem[0x301] = 0x01 },
			[]string{"R0200", "R0201", "R0040", "R0041", "R0301", "R0301", "W0301=01", "W0301=02"}},
		{"NOP reads the next byte", 0x200, []byte{0xea},
			nil, []string{"R0200", "R0201"}},
		{"PLA reads the stack before pulling", 0x200, []byte{0x68},
			func(r *rig) { r.mem[0x1fe] = 0x80 },
			[]string{"R0200", "R0201", "R01FD", "R01FE"}},
		{"PHA", 0x200, []byte{0x48},
			func(r *rig) { r.cpu.A = 0x77 },
			[]string{"R0200", "R0201", "W01FD=77"}},
		{"JSR pushes address of last operand byte", 0x200, []byte{0x20, 0x00, 0x03},
			nil,
			[]string{"R0200", "R0201", "R01FD", "W01FD=02", "W01FC=02", "R0202"}},
		{"RTS dummy-reads the return address", 0x200, []byte{0x60},
			func(r *rig) { r.cpu.S = 0xfb; r.mem[0x1fc], r.mem[0x1fd] = 0x02, 0x02 },
			[]string{"R0200", "R0201", "R01FB", "R01FC", "R01FD", "R0202"}},
		{"BRK pushes B and U", 0x200, []byte{0x00},
			func(r *rig) { r.setVectors() },
			[]string{"R0200", "R0201", "W01FD=02", "W01FC=02", "W01FB=30", "RFFFE", "RFFFF"}},
		{"JMP indirect takes the high byte from the same page", 0x200, []byte{0x6c, 0xff, 0x03},
			func(r *rig) { r.mem[0x3ff], r.mem[0x300] = 0x34, 0x05; r.mem[0x400] = 0x99 },
			[]string{"R0200", "R0201", "R0202", "R03FF", "R0300"}},
		{"BNE taken same page", 0x200, []byte{0xd0, 0x05},
			nil, []string{"R0200", "R0201", "R0202"}},
		{"BNE taken page cross", 0x2f0, []byte{0xd0, 0x20},
			nil, []string{"R02F0", "R02F1", "R02F2", "R0212"}},
		{"BNE not taken", 0x200, []byte{0xd0, 0x05},
			func(r *rig) { r.cpu.P = FlagZ },
			[]string{"R0200", "R0201"}},
		{"SHY abs,X same page stores Y & (H+1)", 0x200, []byte{0x9c, 0x10, 0x12},
			func(r *rig) { r.cpu.X = 1; r.cpu.Y = 0xff },
			[]string{"R0200", "R0201", "R0202", "R1211", "W1211=13"}},
		{"SHY abs,X page cross moves the target high byte", 0x200, []byte{0x9c, 0xf0, 0x12},
			func(r *rig) { r.cpu.X = 0x20; r.cpu.Y = 0x55 },
			[]string{"R0200", "R0201", "R0202", "R1210", "W1110=11"}},
		{"SHA (zp),Y same page", 0x200, []byte{0x93, 0x40},
			func(r *rig) {
				r.mem[0x40], r.mem[0x41] = 0x00, 0x03
				r.cpu.Y = 1
				r.cpu.A, r.cpu.X = 0xff, 0x0f
			},
			[]string{"R0200", "R0201", "R0040", "R0041", "R0301", "W0301=04"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(Model{}, true, tt.at, tt.prog...)
			if tt.setup != nil {
				tt.setup(r)
			}
			r.cpu.Step()
			if got := r.trace(); !slices.Equal(got, tt.want) {
				t.Fatalf("trace\n got %v\nwant %v", got, tt.want)
			}
			if got := r.cpu.Cycles; got != uint64(len(tt.want)) {
				t.Fatalf("Cycles = %d, want %d", got, len(tt.want))
			}
			for i, a := range r.log {
				if a.cycle != uint64(i) {
					t.Fatalf("access %d happened at cycle %d", i, a.cycle)
				}
			}
		})
	}
}

// TestRMWResult checks the data results of the combined undocumented
// RMW opcodes and the ANE and LXA magic constants. Expected values are worked
// by hand from the operation definitions in "No More Secrets".
func TestOperationResults(t *testing.T) {
	tests := []struct {
		name   string
		prog   []byte
		setup  func(c *CPU, mem *[65536]byte)
		wantA  byte
		wantX  byte
		wantP  byte
		wantMu map[uint16]byte
	}{
		{"SLO: ASL memory then ORA", []byte{0x07, 0x10},
			func(c *CPU, m *[65536]byte) { c.A = 0x01; m[0x10] = 0x81 },
			0x03, 0, FlagC, map[uint16]byte{0x10: 0x02}},
		{"DCP: DEC memory then CMP", []byte{0xc7, 0x10},
			func(c *CPU, m *[65536]byte) { c.A = 0x05; m[0x10] = 0x06 },
			0x05, 0, FlagC | FlagZ, map[uint16]byte{0x10: 0x05}},
		{"ISC: INC memory then SBC", []byte{0xe7, 0x10},
			func(c *CPU, m *[65536]byte) { c.A = 0x05; c.P = FlagC; m[0x10] = 0x01 },
			0x03, 0, FlagC, map[uint16]byte{0x10: 0x02}},
		{"RRA: ROR memory then ADC with the rotated carry", []byte{0x67, 0x10},
			func(c *CPU, m *[65536]byte) { c.A = 0x10; m[0x10] = 0x03 },
			0x12, 0, 0, map[uint16]byte{0x10: 0x01}},
		{"LAX loads A and X", []byte{0xa7, 0x10},
			func(c *CPU, m *[65536]byte) { m[0x10] = 0x80 },
			0x80, 0x80, FlagN, nil},
		{"SAX stores A and X", []byte{0x87, 0x10},
			func(c *CPU, m *[65536]byte) { c.A = 0xf0; c.X = 0x3c },
			0xf0, 0x3c, 0, map[uint16]byte{0x10: 0x30}},
		{"ANE: (A|magic)&X&imm", []byte{0x8b, 0x3c},
			func(c *CPU, m *[65536]byte) { c.A = 0x0f; c.X = 0xf3; c.Model.ANEMagic = 0xee },
			0x20, 0xf3, 0, nil},
		{"LXA: (A|magic)&imm into A and X", []byte{0xab, 0xfc},
			func(c *CPU, m *[65536]byte) { c.A = 0x0f; c.Model.LXAMagic = 0xee },
			0xec, 0xec, FlagN, nil},
		{"SBX: (A&X)-imm into X", []byte{0xcb, 0x01},
			func(c *CPU, m *[65536]byte) { c.A = 0xff; c.X = 0x03 },
			0xff, 0x02, FlagC, nil},
		{"ANC copies N to C", []byte{0x0b, 0x80},
			func(c *CPU, m *[65536]byte) { c.A = 0xff },
			0x80, 0, FlagN | FlagC, nil},
		{"ALR: AND then LSR", []byte{0x4b, 0x03},
			func(c *CPU, m *[65536]byte) { c.A = 0xff },
			0x01, 0, FlagC, nil},
		{"ARR binary: C from bit 6, V from bit 6 xor 5", []byte{0x6b, 0xff},
			func(c *CPU, m *[65536]byte) { c.A = 0xff; c.P = FlagC },
			0xff, 0, FlagN | FlagC, nil},
		{"LAS: M & S into A, X and S", []byte{0xbb, 0x00, 0x03},
			func(c *CPU, m *[65536]byte) { c.S = 0xf0; m[0x300] = 0x3c },
			0x30, 0x30, 0, nil},
		{"SBC $EB behaves as SBC", []byte{0xeb, 0x01},
			func(c *CPU, m *[65536]byte) { c.A = 0x05; c.P = FlagC },
			0x04, 0, FlagC, nil},
		{"binary ADC signed overflow", []byte{0x69, 0x50},
			func(c *CPU, m *[65536]byte) { c.A = 0x50 },
			0xa0, 0, FlagN | FlagV, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(Model{}, false, 0x200, tt.prog...)
			if tt.setup != nil {
				tt.setup(r.cpu, &r.cpu.RAM)
			}
			r.cpu.Step()
			c := r.cpu
			if c.A != tt.wantA || c.X != tt.wantX || c.P != tt.wantP {
				t.Fatalf("A=%02x X=%02x P=%02x, want A=%02x X=%02x P=%02x", c.A, c.X, c.P, tt.wantA, tt.wantX, tt.wantP)
			}
			for a, v := range tt.wantMu {
				if c.RAM[a] != v {
					t.Fatalf("mem[%04x] = %02x, want %02x", a, c.RAM[a], v)
				}
			}
		})
	}
}

// TestDecimal checks NMOS decimal ADC and SBC, including invalid BCD digits.
// Every expectation is worked by hand from the algorithm in Bruce Clark,
// "Decimal Mode" (6502.org): ADC takes A and C from the corrected sum, Z
// from the binary sum, N and V from the signed intermediate; SBC takes all
// flags from the binary difference. A regression breaks BCD scores and
// clocks in tunes that use decimal arithmetic.
func TestDecimal(t *testing.T) {
	const (
		adc = 0x69
		sbc = 0xe9
	)
	tests := []struct {
		name  string
		op    byte
		a, b  byte
		carry bool
		wantA byte
		wantP byte // N, V, Z, C only
	}{
		{"12+34", adc, 0x12, 0x34, false, 0x46, 0},
		{"99+01 gives Z clear on NMOS", adc, 0x99, 0x01, false, 0x00, FlagN | FlagC},
		{"50+50", adc, 0x50, 0x50, false, 0x00, FlagN | FlagV | FlagC},
		{"00+00", adc, 0x00, 0x00, false, 0x00, FlagZ},
		{"58+46+1", adc, 0x58, 0x46, true, 0x05, FlagN | FlagV | FlagC},
		{"invalid low digit 0F+01", adc, 0x0f, 0x01, false, 0x16, 0},
		{"invalid high digit A0+10", adc, 0xa0, 0x10, false, 0x10, FlagN | FlagC},
		{"46-12", sbc, 0x46, 0x12, true, 0x34, FlagC},
		{"00-01 borrows to 99", sbc, 0x00, 0x01, true, 0x99, FlagN},
		{"40-13 with borrow in", sbc, 0x40, 0x13, false, 0x26, FlagC},
		{"10-10", sbc, 0x10, 0x10, true, 0x00, FlagZ | FlagC},
		{"invalid low digit 1F-01", sbc, 0x1f, 0x01, true, 0x1e, FlagC},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(Model{}, false, 0x200, tt.op, tt.b)
			c := r.cpu
			c.A, c.P = tt.a, FlagD
			if tt.carry {
				c.P |= FlagC
			}
			c.Step()
			if c.A != tt.wantA {
				t.Errorf("A = %02x, want %02x", c.A, tt.wantA)
			}
			if got := c.P & (FlagN | FlagV | FlagZ | FlagC); got != tt.wantP {
				t.Errorf("P = %02x, want %02x", got, tt.wantP)
			}
			if c.P&FlagD == 0 {
				t.Error("D flag lost")
			}
		})
	}
}

// TestInterruptTiming covers the poll point and its delays. Expected
// behavior is the task specification (poll at the end of the second-to-last
// cycle; taken same-page branch polls only in its second cycle; CLI, SEI and
// PLP delays; RTI immediate), as
// described on the nesdev wiki page "CPU interrupts" for the same 6502 core.
// A regression makes tunes that rely on exact raster IRQ latency drift.
func TestInterruptTiming(t *testing.T) {
	const irqVec, nmiVec = 0x0400, 0x0500
	assertIRQ := func(c *CPU) { c.SetIRQ(0, true) }
	tests := []struct {
		name       string
		at         uint16
		prog       []byte
		setup      func(r *rig)
		assertAt   uint64 // cycle at which the line is asserted
		assert     func(c *CPU)
		steps      int // instructions, then one interrupt sequence
		wantPC     uint16
		wantPushed uint16
		wantPCNow  uint16 // PC after the last step
		wantP      byte   // mask 0x14 of the pushed status
		wantMask   byte
	}{
		{name: "asserted before the last cycle is taken after the instruction",
			at: 0x200, prog: []byte{0xea, 0xea}, assertAt: 0, assert: assertIRQ,
			steps: 1, wantPushed: 0x201, wantPCNow: irqVec},
		{name: "asserted in the last cycle waits one instruction",
			at: 0x200, prog: []byte{0xea, 0xea}, assertAt: 1, assert: assertIRQ,
			steps: 2, wantPushed: 0x202, wantPCNow: irqVec},
		{name: "taken same-page branch has no poll in its last cycle",
			at: 0x200, prog: []byte{0xd0, 0x02, 0, 0, 0xea, 0xea}, assertAt: 1, assert: assertIRQ,
			steps: 2, wantPushed: 0x205, wantPCNow: irqVec},
		// Visual6502 wiki: a branch polls in cycle 2 like a two-cycle
		// instruction; also seen black-box in libsidplayfp 3.1.2.
		{name: "taken same-page branch polls in its second cycle",
			at: 0x200, prog: []byte{0xd0, 0x02, 0, 0, 0xea, 0xea}, assertAt: 0, assert: assertIRQ,
			steps: 1, wantPushed: 0x204, wantPCNow: irqVec},
		{name: "not-taken branch polls",
			at: 0x200, prog: []byte{0xd0, 0x02, 0xea},
			setup:    func(r *rig) { r.cpu.P = FlagZ },
			assertAt: 0, assert: assertIRQ,
			steps: 1, wantPushed: 0x202, wantPCNow: irqVec, wantP: FlagZ, wantMask: FlagZ},
		{name: "taken page-crossing branch polls",
			at: 0x2f0, prog: []byte{0xd0, 0x20},
			assertAt: 1, assert: assertIRQ,
			steps: 1, wantPushed: 0x312, wantPCNow: irqVec},
		{name: "CLI takes effect one instruction late",
			at: 0x200, prog: []byte{0x58, 0xea, 0xea},
			setup:    func(r *rig) { r.cpu.P = FlagI },
			assertAt: 0, assert: assertIRQ,
			steps: 2, wantPushed: 0x202, wantPCNow: irqVec},
		{name: "SEI does not stop an IRQ polled before it",
			at: 0x200, prog: []byte{0x78, 0xea},
			assertAt: 0, assert: assertIRQ,
			steps: 1, wantPushed: 0x201, wantPCNow: irqVec, wantP: FlagI, wantMask: FlagI},
		{name: "PLP takes effect one instruction late",
			at: 0x200, prog: []byte{0x28, 0xea, 0xea},
			setup:    func(r *rig) { r.cpu.P = FlagI; r.cpu.S = 0xfc; r.mem[0x1fd] = 0 },
			assertAt: 0, assert: assertIRQ,
			steps: 2, wantPushed: 0x202, wantPCNow: irqVec},
		{name: "RTI takes effect immediately",
			at: 0x200, prog: []byte{0x40},
			setup: func(r *rig) {
				r.cpu.P = FlagI
				r.cpu.S = 0xfa
				r.mem[0x1fb], r.mem[0x1fc], r.mem[0x1fd] = 0, 0x00, 0x03
			},
			assertAt: 0, assert: assertIRQ,
			steps: 1, wantPushed: 0x300, wantPCNow: irqVec},
		{name: "masked IRQ is ignored",
			at: 0x200, prog: []byte{0xea, 0xea},
			setup:    func(r *rig) { r.cpu.P = FlagI },
			assertAt: 0, assert: assertIRQ,
			steps: 2, wantPCNow: 0x202, wantPushed: 0},
		{name: "NMI edge pushes B clear and uses the NMI vector",
			at: 0x200, prog: []byte{0xea, 0xea}, assertAt: 0,
			assert: func(c *CPU) { c.SetNMI(true) },
			steps:  1, wantPushed: 0x201, wantPCNow: nmiVec, wantP: 0, wantMask: FlagB},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(Model{}, true, tt.at, tt.prog...)
			r.setVectors()
			if tt.setup != nil {
				tt.setup(r)
			}
			r.at(tt.assertAt, tt.assert)
			r.steps(tt.steps)
			cyclesBefore := r.cpu.Cycles
			if tt.wantPushed != 0 {
				r.steps(1) // the interrupt sequence
				if got := r.cpu.Cycles - cyclesBefore; got != 7 {
					t.Fatalf("interrupt sequence took %d cycles, want 7", got)
				}
				if got := r.pushedPC(); got != tt.wantPushed {
					t.Fatalf("pushed PC = %04x, want %04x", got, tt.wantPushed)
				}
				if got := r.mem[0x1fb] & tt.wantMask; got != tt.wantP {
					t.Fatalf("pushed P & %02x = %02x, want %02x", tt.wantMask, got, tt.wantP)
				}
				if r.mem[0x1fb]&FlagU == 0 {
					t.Fatal("pushed P lacks U")
				}
			}
			if r.cpu.PC != tt.wantPCNow {
				t.Fatalf("PC = %04x, want %04x", r.cpu.PC, tt.wantPCNow)
			}
		})
	}
}

// TestInterruptSequence checks the 7 bus cycles of an IRQ: two reads of
// PC, three pushes and the two vector reads (MCS6500 manual, 64doc).
func TestInterruptSequence(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0xea, 0xea)
	r.setVectors()
	r.cpu.SetIRQ(0, true)
	r.steps(1)
	r.log = nil
	r.steps(1)
	want := []string{"R0201", "R0201", "W01FD=02", "W01FC=01", "W01FB=20", "RFFFE", "RFFFF"}
	if got := r.trace(); !slices.Equal(got, want) {
		t.Fatalf("trace\n got %v\nwant %v", got, want)
	}
	if r.cpu.P&FlagI == 0 {
		t.Error("I not set by the interrupt")
	}
}

// TestNMITakesOverBRK: an NMI edge that arrives before the vector fetch
// of BRK replaces the vector, while the pushed B stays set (nesdev wiki,
// "CPU interrupts", interrupt hijacking). Without it a game's NMI is lost
// or runs after the BRK handler.
func TestNMITakesOverBRK(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0x00)
	r.setVectors()
	r.at(3, func(c *CPU) { c.SetNMI(true) })
	r.steps(1)
	want := []string{"R0200", "R0201", "W01FD=02", "W01FC=02", "W01FB=30", "RFFFA", "RFFFB"}
	if got := r.trace(); !slices.Equal(got, want) {
		t.Fatalf("trace\n got %v\nwant %v", got, want)
	}
	if r.cpu.PC != 0x500 {
		t.Fatalf("PC = %04x, want 0500", r.cpu.PC)
	}
	// The edge is consumed: the next boundary starts no second NMI.
	r.cpu.PC = 0x200
	r.log = nil
	r.steps(1)
	if got := r.trace()[5]; got != "RFFFE" {
		t.Fatalf("second BRK used vector read %s, want RFFFE", got)
	}
}

// TestRDY: a low RDY holds read cycles, Cycles keeps advancing, and the
// three consecutive writes of BRK complete. Per the 6502 datasheet the CPU
// only halts on a read cycle.
func TestRDY(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0x00)
	r.setVectors()
	r.at(2, func(c *CPU) {
		c.SetRDY(true)
		c.NextEvent = 10
		r.event = func(c *CPU) {
			c.SetRDY(false)
			c.NextEvent = ^uint64(0)
		}
	})
	r.steps(1)
	want := []access{
		{0, 0x200, 0x00, false}, {1, 0x201, 0, false},
		{2, 0x1fd, 0x02, true}, {3, 0x1fc, 0x02, true}, {4, 0x1fb, 0x30, true},
		{10, 0xfffe, 0x00, false}, {11, 0xffff, 0x04, false},
	}
	if !slices.Equal(r.log, want) {
		t.Fatalf("log\n got %v\nwant %v", r.log, want)
	}
	if r.cpu.Cycles != 12 {
		t.Fatalf("Cycles = %d, want 12", r.cpu.Cycles)
	}
}

// TestRDYRepollsInLastCycle: when RDY holds the last cycle of an
// instruction, the CPU polls again when it resumes, so an NMI that arrives
// during the stall is taken after that instruction. The 6502 documents say
// nothing on this; it is what VICE 3.10 does in a black-box badline probe,
// and Bullet in the Head (Rosenbaum) jams at 59 s without it.
func TestRDYRepollsInLastCycle(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0xea, 0xea, 0xea)
	r.setVectors()
	r.at(1, func(c *CPU) { // the last cycle of the first NOP
		c.SetRDY(true)
		c.NextEvent = 5
		r.event = func(c *CPU) {
			c.SetNMI(true)
			c.NextEvent = 10
			r.event = func(c *CPU) {
				c.SetRDY(false)
				c.NextEvent = ^uint64(0)
			}
		}
	})
	r.steps(2)
	if got := uint16(r.mem[0x1fd])<<8 | uint16(r.mem[0x1fc]); got != 0x201 {
		t.Fatalf("pushed PC = %04x, want 0201 (NMI taken after the stalled NOP)", got)
	}
}

// TestRDYDropsSHYMask: when RDY held the cycle before the write, SHY stores
// Y without & (H+1) and the page-cross target uses that value (task spec,
// after the "No More Secrets" description of the unstable stores).
func TestRDYDropsSHYMask(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0x9c, 0xf0, 0x12)
	r.cpu.X, r.cpu.Y = 0x20, 0x55
	r.at(3, func(c *CPU) {
		c.SetRDY(true)
		c.NextEvent = 6
		r.event = func(c *CPU) {
			c.SetRDY(false)
			c.NextEvent = ^uint64(0)
		}
	})
	r.steps(1)
	last := r.log[len(r.log)-1]
	if want := (access{7, 0x5510, 0x55, true}); last != want {
		t.Fatalf("write = %v, want %v", last, want)
	}
}

// TestReset: seven cycles, two PC reads, three stack reads with no writes,
// then the reset vector; S drops by three and I is set.
func TestReset(t *testing.T) {
	r := newRig(Model{}, true, 0x300)
	r.setVectors()
	r.cpu.A, r.cpu.X = 0x11, 0x22
	r.cpu.Reset()
	want := []string{"R0300", "R0300", "R01FD", "R01FC", "R01FB", "RFFFC", "RFFFD"}
	if got := r.trace(); !slices.Equal(got, want) {
		t.Fatalf("trace\n got %v\nwant %v", got, want)
	}
	c := r.cpu
	if c.S != 0xfa || c.P&FlagI == 0 || c.PC != 0x600 || c.Cycles != 7 || c.A != 0x11 || c.X != 0x22 {
		t.Fatalf("S=%02x P=%02x PC=%04x Cycles=%d A=%02x X=%02x", c.S, c.P, c.PC, c.Cycles, c.A, c.X)
	}
}

// TestJam: a JAM opcode takes 11 reads (SingleStepTests traces), then further steps read $FFFF one cycle at
// a time, and Reset recovers.
func TestJam(t *testing.T) {
	r := newRig(Model{}, true, 0x200, 0x02)
	r.setVectors()
	r.steps(1)
	if !r.cpu.Jammed {
		t.Fatal("not jammed")
	}
	want := []string{"R0200", "R0201", "RFFFF", "RFFFE", "RFFFE", "RFFFF", "RFFFF", "RFFFF", "RFFFF", "RFFFF", "RFFFF"}
	if got := r.trace(); !slices.Equal(got, want) || r.cpu.PC != 0x201 {
		t.Fatalf("jam trace %v PC=%04x", got, r.cpu.PC)
	}
	r.log = nil
	r.steps(3)
	if got, want := r.trace(), []string{"RFFFF", "RFFFF", "RFFFF"}; !slices.Equal(got, want) {
		t.Fatalf("trace %v, want %v", got, want)
	}
	r.cpu.Reset()
	if r.cpu.Jammed {
		t.Fatal("Reset did not clear Jammed")
	}
}

// TestPort covers the 6510 port: output bits, pull-ups, the cassette sense
// bit, and the decay of floating bits that were last driven as output. The
// timing boundary is PortDecay cycles after the DDR write (task spec; the
// pull-up and floating-bit behavior follows the C64 Programmer's Reference
// Guide memory map entry for $0001 and the C64-Wiki "Floating bits" notes).
func TestPort(t *testing.T) {
	model := Model{Port: true, PortDecay: 100}
	prog := []byte{
		0xa9, 0xff, 0x85, 0x00, // LDA #$FF; STA $00: all outputs
		0xa9, 0xc8, 0x85, 0x01, // LDA #$C8; STA $01: bits 7, 6, 3 high
		0xa9, 0x00, 0x85, 0x00, // LDA #$00; STA $00: all inputs
		0xad, 0x01, 0x00, // LDA $01
	}
	for _, tt := range []struct {
		name  string
		after uint64 // cycles after the DDR write at which the read happens
		want  byte
	}{
		{"held just before the decay", 99, 0xc8 | 0x07 | 0x10},
		{"decayed at PortDecay", 100, 0x07 | 0x10},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(model, false, 0x200, prog...)
			r.steps(6)
			w := r.cpu.Cycles - 1           // cycle of the DDR write
			r.cpu.Cycles = w + tt.after - 3 // LDA abs reads on its 4th cycle
			r.steps(1)
			if r.cpu.A != tt.want {
				t.Fatalf("A = %02x, want %02x", r.cpu.A, tt.want)
			}
		})
	}

	t.Run("bit 5 output reads back, bit 4 and 0-2 are pulled up", func(t *testing.T) {
		r := newRig(model, false, 0x200, 0xa9, 0x20, 0x85, 0x00, 0x85, 0x01, 0xa5, 0x01)
		r.steps(4)
		if r.cpu.A != 0x20|0x07|0x10 {
			t.Fatalf("A = %02x, want 37", r.cpu.A)
		}
	})

	t.Run("OnPort and RAM mirror", func(t *testing.T) {
		r := newRig(model, false, 0x200, 0xa9, 0x0f, 0x85, 0x00, 0xa9, 0xaa, 0x85, 0x01)
		var lines []byte
		r.cpu.OnPort = func(l byte) { lines = append(lines, l) }
		r.steps(4)
		// (data & dir) | ^dir: pull-ups on the inputs.
		if !slices.Equal(lines, []byte{0xf0, 0xfa}) {
			t.Fatalf("lines = %02x, want [f0 fa]", lines)
		}
		if r.cpu.RAM[0] != 0x0f || r.cpu.RAM[1] != 0xaa {
			t.Fatalf("RAM[0..1] = %02x %02x", r.cpu.RAM[0], r.cpu.RAM[1])
		}
	})

	t.Run("plain 6502 has no port", func(t *testing.T) {
		r := newRig(Model{}, false, 0x200, 0xa9, 0x55, 0x85, 0x01, 0xa9, 0x00, 0xa5, 0x01)
		r.steps(4)
		if r.cpu.A != 0x55 {
			t.Fatalf("A = %02x, want 55", r.cpu.A)
		}
	})
}

// cycleRows holds the base cycle count of each opcode, 16 rows of 16: the
// per-opcode timing table of the MCS6500 manual for the documented set and
// the 64doc table for the undocumented ones. J is JAM, b a branch.
var cycleRows = [16]string{
	"76J8335532224466", "b5J8446624274477",
	"66J8335542224466", "b5J8446624274477",
	"66J8335532223466", "b5J8446624274477",
	"66J8335542225466", "b5J8446624274477",
	"2626333322224444", "b6J6444425255555",
	"2626333322224444", "b5J5444424244444",
	"2628335522224466", "b5J8446624274477",
	"2628335522224466", "b5J8446624274477",
}

// TestAllOpcodes runs every opcode without page crossing: each must take the
// tabled cycle count and do exactly one bus access per cycle.
func TestAllOpcodes(t *testing.T) {
	for op := range 256 {
		for _, p := range []byte{0, 0xff &^ FlagB &^ FlagU, FlagD} {
			r := newRig(Model{}, true, 0x200, byte(op), 0x10, 0x03)
			r.setVectors()
			r.cpu.P = p
			r.cpu.Step()
			c := r.cpu
			ch := cycleRows[op>>4][op&15]
			switch ch {
			case 'J':
				if !c.Jammed || c.Cycles != 11 {
					t.Fatalf("op %02x: Jammed=%v Cycles=%d", op, c.Jammed, c.Cycles)
				}
			case 'b':
				if c.Cycles < 2 || c.Cycles > 4 {
					t.Fatalf("op %02x: branch took %d cycles", op, c.Cycles)
				}
			default:
				if want := uint64(ch - '0'); c.Cycles != want {
					t.Fatalf("op %02x P=%02x: %d cycles, want %d", op, p, c.Cycles, want)
				}
			}
			if uint64(len(r.log)) != c.Cycles {
				t.Fatalf("op %02x: %d bus accesses in %d cycles", op, len(r.log), c.Cycles)
			}
			for i, a := range r.log {
				if a.cycle != uint64(i) {
					t.Fatalf("op %02x: access %d at cycle %d", op, i, a.cycle)
				}
			}
		}
	}
}
