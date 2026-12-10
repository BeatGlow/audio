package mos6510

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// benchBus takes IO page accesses and does nothing with them.
type benchBus struct{}

func (benchBus) Read(uint16) byte   { return 0 }
func (benchBus) Write(uint16, byte) {}
func (benchBus) Event(c *CPU)       { c.NextEvent = math.MaxUint64 }

// benchBudget is the cycle budget of one benchmark iteration.
const benchBudget = 1_000_000

// asm is a tiny assembler: bytes plus backward labels and forward patches.
type asm struct {
	b []byte
}

func (a *asm) emit(v ...byte) { a.b = append(a.b, v...) }
func (a *asm) pc() int        { return len(a.b) }

// branch emits a relative branch to a label already defined.
func (a *asm) branch(op byte, target int) {
	a.emit(op, byte(int8(target-(a.pc()+2))))
}

// fwd emits a branch with a zero offset and returns its position.
func (a *asm) fwd(op byte) int {
	a.emit(op, 0)
	return a.pc() - 1
}

// patch points the forward branch at pos to the current position.
func (a *asm) patch(pos int) { a.b[pos] = byte(int8(a.pc() - (pos + 1))) }

// benchProgram builds the player-like loop at org. With io set the stores
// that would go to RAM pages go to $D400 and $D401 instead.
func benchProgram(org uint16, io bool) []byte {
	var a asm
	hi := func(p byte) byte {
		if io {
			return 0xd4
		}
		return p
	}
	sub := org + 0x100 // subroutine lives apart from the loop

	a.emit(0xa2, 0x00) // LDX #0
	a.emit(0xa0, 0x10) // LDY #$10
	loop := a.pc()
	a.emit(0xa5, 0x10)           // LDA $10
	a.emit(0x85, 0x11)           // STA $11
	a.emit(0xad, 0x00, 0x03)     // LDA $0300
	a.emit(0x69, 0x03)           // ADC #3
	a.emit(0x8d, 0x01, hi(0x03)) // STA $0301 or $D401
	a.emit(0xbd, 0x00, 0x03)     // LDA $0300,X
	a.emit(0x9d, 0x00, hi(0x04)) // STA $0400,X or $D400,X
	a.emit(0xb9, 0xf0, 0x03)     // LDA $03F0,Y (page cross for Y>=$10)
	a.emit(0xb1, 0x20)           // LDA ($20),Y
	a.emit(0x91, 0x22)           // STA ($22),Y
	a.emit(0x18)                 // CLC
	a.emit(0x65, 0x12)           // ADC $12
	a.emit(0xe9, 0x01)           // SBC #1
	a.emit(0x0a)                 // ASL A
	a.emit(0x46, 0x13)           // LSR $13
	a.emit(0x2e, 0x02, 0x03)     // ROL $0302
	a.emit(0xe6, 0x14)           // INC $14
	a.emit(0xce, 0x03, 0x03)     // DEC $0303
	a.emit(0xe8)                 // INX
	a.emit(0xc9, 0x80)           // CMP #$80
	skip := a.fwd(0x90)          // BCC skip
	a.emit(0x49, 0x55)           // EOR #$55
	a.patch(skip)
	a.emit(0xa7, 0x10)                               // LAX $10
	a.emit(0xc7, 0x15)                               // DCP $15
	a.emit(0x20, byte(sub), byte(sub>>8))            // JSR sub
	a.emit(0x88)                                     // DEY
	a.branch(0xd0, loop)                             // BNE loop
	a.emit(0xa0, 0x10)                               // LDY #$10
	a.emit(0x4c, byte(org)+byte(loop), byte(org>>8)) // JMP loop

	for len(a.b) < 0x100 {
		a.emit(0xea)
	}
	a.emit(0x48)       // PHA
	a.emit(0x8a)       // TXA
	a.emit(0x29, 0x0f) // AND #$0f
	a.emit(0xaa)       // TAX
	a.emit(0x68)       // PLA
	a.emit(0x60)       // RTS
	return a.b
}

func benchSetup(io bool) *CPU {
	const org = 0x0800
	c := New(benchBus{}, Model{})
	c.NextEvent = math.MaxUint64
	if io {
		c.IO[0xd4] = true
	}
	copy(c.RAM[org:], benchProgram(org, io))
	// Zero page pointers to $0500 and $0600, and some data.
	c.RAM[0x20], c.RAM[0x21] = 0x00, 0x05
	c.RAM[0x22], c.RAM[0x23] = 0x00, 0x06
	for i := 0x10; i < 0x18; i++ {
		c.RAM[i] = byte(i * 37)
	}
	for i := 0x300; i < 0x400; i++ {
		c.RAM[i] = byte(i * 91)
	}
	c.S = 0xff
	c.PC = org
	return c
}

func benchLoop(b *testing.B, io bool) {
	c := benchSetup(io)
	b.ReportAllocs()
	b.ResetTimer()
	start := c.Cycles
	for i := 0; i < b.N; i++ {
		c.RunUntil(c.Cycles + benchBudget)
	}
	b.StopTimer()
	b.ReportMetric(float64(c.Cycles-start)/b.Elapsed().Seconds(), "cycles/s")
}

func BenchmarkOpcodeMix(b *testing.B) { benchLoop(b, false) }
func BenchmarkIOMix(b *testing.B)     { benchLoop(b, true) }

func BenchmarkDormann(b *testing.B) {
	dir := os.Getenv("DORMANN_6502_DIR")
	if dir == "" {
		b.Skip("DORMANN_6502_DIR not set")
	}
	image, err := os.ReadFile(filepath.Join(dir, "bin_files", "6502_functional_test.bin"))
	if err != nil || len(image) != 65536 {
		b.Skip("6502_functional_test.bin not available")
	}
	c := New(dormannBus{}, Model{})
	b.ReportAllocs()
	b.ResetTimer()
	var total uint64
	for i := 0; i < b.N; i++ {
		*c = CPU{bus: dormannBus{}}
		copy(c.RAM[:], image)
		c.PC = dormannStartAddr
		c.NextEvent = math.MaxUint64
		for c.Cycles < dormannMaxCycles {
			prev := c.PC
			c.Step()
			if c.PC == prev {
				break
			}
		}
		if c.PC != dormannSuccessAddr {
			b.Fatalf("trapped at $%04X", c.PC)
		}
		total += c.Cycles
	}
	b.StopTimer()
	b.ReportMetric(float64(total)/b.Elapsed().Seconds(), "cycles/s")
}

// playCalls is the number of play calls per benchmark iteration.
const playCalls = 1000

// callRoutine runs the routine at addr through a JSR stub and a JMP * trap.
func callRoutine(b testing.TB, c *CPU, addr uint16, a byte) {
	const stub = 0x0800
	c.RAM[stub+0] = 0x20 // JSR addr
	c.RAM[stub+1] = byte(addr)
	c.RAM[stub+2] = byte(addr >> 8)
	c.RAM[stub+3] = 0x4c // JMP stub+3
	c.RAM[stub+4] = byte((stub + 3) & 0xff)
	c.RAM[stub+5] = byte((stub + 3) >> 8)
	c.A, c.S, c.PC = a, 0xff, stub
	limit := c.Cycles + 5_000_000
	for c.PC != stub+3 {
		if c.Cycles > limit || c.Jammed {
			b.Fatalf("routine $%04X did not return, PC=$%04X", addr, c.PC)
		}
		c.Step()
	}
}

func BenchmarkPlayRoutine(b *testing.B) {
	files, err := filepath.Glob("../../testdata/*.sid")
	if err != nil || len(files) == 0 {
		b.Skip("no PSID files in testdata")
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(strings.TrimSuffix(filepath.Base(name), ".sid"), func(b *testing.B) {
			if len(data) < 0x7c || string(data[:4]) != "PSID" {
				b.Skip("not a PSID file")
			}
			be := binary.BigEndian.Uint16
			off := int(be(data[6:]))
			load, init, play := be(data[8:]), be(data[10:]), be(data[12:])
			start := be(data[16:])
			body := data[off:]
			if load == 0 {
				load = binary.LittleEndian.Uint16(body)
				body = body[2:]
			}
			if play == 0 || start == 0 {
				b.Skip("no play address")
			}
			c := New(benchBus{}, Model{})
			c.NextEvent = math.MaxUint64
			c.IO[0xd4] = true
			copy(c.RAM[load:], body)
			callRoutine(b, c, init, byte(start-1))
			b.ReportAllocs()
			b.ResetTimer()
			c0 := c.Cycles
			for i := 0; i < b.N; i++ {
				for j := 0; j < playCalls; j++ {
					callRoutine(b, c, play, 0)
				}
			}
			b.StopTimer()
			calls := float64(b.N) * playCalls
			b.ReportMetric(float64(c.Cycles-c0)/b.Elapsed().Seconds(), "cycles/s")
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/calls, "ns/play")
		})
	}
}
