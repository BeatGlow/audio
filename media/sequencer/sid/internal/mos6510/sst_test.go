package mos6510

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// The SingleStepTests 6502 suite (MIT, https://github.com/SingleStepTests/65x02,
// path 6502/v1) as compact binary files under testdata/heavy/sst6502. The
// layout is documented in testdata/heavy/sst6502/convert/format.go; the reader
// below is a self-contained copy of its decoder.

const (
	sstDir = "../../../../../testdata/heavy/sst6502/"

	// sstMagic is the constant of the unstable ANE ($8B) and LXA ($AB)
	// opcodes that the data implies; TestSSTMagic derives it from the tests.
	sstMagic = 0xee

	// sstMaxReport is the number of mismatches shown per opcode.
	sstMaxReport = 3
)

// sstJam lists the JAM opcodes. The data expects the instruction to take 11
// cycles: the opcode and operand fetches, reads of $FFFF, $FFFE, $FFFE and
// $FFFF, then six more reads of $FFFF. PC ends one byte past the opcode, and
// registers and RAM do not change.
var sstJam = [...]byte{0x02, 0x12, 0x22, 0x32, 0x42, 0x52, 0x62, 0x72, 0x92, 0xb2, 0xd2, 0xf2}

type sstEntry struct {
	Addr uint16
	Val  byte
}

type sstState struct {
	PC            uint16
	S, A, X, Y, P byte
	RAM           []sstEntry
}

type sstCycle struct {
	Addr  uint16
	Val   byte
	Write bool
}

type sstTest struct {
	Initial, Final sstState
	Cycles         []sstCycle
}

type sstReader struct {
	b   []byte
	err error
}

func (r *sstReader) u8() byte {
	if len(r.b) < 1 {
		r.err = io.ErrUnexpectedEOF
		return 0
	}
	v := r.b[0]
	r.b = r.b[1:]
	return v
}

func (r *sstReader) u16() uint16 {
	if len(r.b) < 2 {
		r.err = io.ErrUnexpectedEOF
		r.b = nil
		return 0
	}
	v := binary.LittleEndian.Uint16(r.b)
	r.b = r.b[2:]
	return v
}

func (r *sstReader) addr(pc uint16, s byte) uint16 {
	switch code := r.u8(); {
	case code < 8:
		return pc + uint16(code)
	case code >= 8 && code < 14:
		return 0xfffa + uint16(code-8)
	case code >= 16 && code < 32:
		return 0x100 | uint16(s+code-16-8)
	case code == 255:
		return r.u16()
	default:
		r.err = fmt.Errorf("bad address code %d", code)
		return 0
	}
}

func sstDecode(data []byte) (opcode byte, tests []sstTest, err error) {
	if len(data) < 12 || string(data[:4]) != "SS65" {
		return 0, nil, errors.New("not an sst6502 file")
	}
	if data[4] != 1 {
		return 0, nil, fmt.Errorf("unsupported version %d", data[4])
	}
	opcode = data[5]
	count := int(binary.LittleEndian.Uint16(data[6:]))
	raw := make([]byte, binary.LittleEndian.Uint32(data[8:]))
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(data[12:])), raw); err != nil {
		return 0, nil, err
	}
	r := &sstReader{b: raw}
	tests = make([]sstTest, count)
	for k := range tests {
		t := &tests[k]
		mask, flags := r.u8(), r.u8()
		i, f := &t.Initial, &t.Final
		i.PC = r.u16()
		i.S, i.A, i.X, i.Y, i.P = r.u8(), r.u8(), r.u8(), r.u8(), r.u8()
		f.PC, f.S, f.A, f.X, f.Y, f.P = i.PC, i.S, i.A, i.X, i.Y, i.P
		if mask&1 != 0 {
			f.PC = r.u16()
		}
		for bit, p := range []*byte{&f.S, &f.A, &f.X, &f.Y, &f.P} {
			if mask&(2<<bit) != 0 {
				*p = r.u8()
			}
		}
		var table []uint16
		var mem []byte
		for range int(r.u8()) {
			a := r.addr(i.PC, i.S)
			v := r.u8()
			i.RAM = append(i.RAM, sstEntry{a, v})
			table = append(table, a)
			mem = append(mem, v)
		}
		for range int(r.u8()) {
			table = append(table, r.addr(i.PC, i.S))
			mem = append(mem, 0)
		}
		for range int(r.u8()) {
			cb := r.u8()
			idx := int(cb & 0x3f)
			if idx >= len(table) {
				return 0, nil, fmt.Errorf("test %d: cycle index %d", k, idx)
			}
			c := sstCycle{Addr: table[idx], Val: mem[idx], Write: cb&0x80 != 0}
			if cb&0x40 != 0 {
				c.Val = r.u8()
			}
			if c.Write {
				mem[idx] = c.Val
			}
			t.Cycles = append(t.Cycles, c)
		}
		var idxs []int
		switch order := mask >> 6; order {
		case 0, 1:
			for x := range table {
				idxs = append(idxs, x)
			}
			if order == 0 {
				slices.SortFunc(idxs, func(a, b int) int { return int(table[a]) - int(table[b]) })
			}
		case 2:
			for range table {
				idxs = append(idxs, int(r.u8()))
			}
		default:
			return 0, nil, fmt.Errorf("test %d: bad RAM order %d", k, order)
		}
		for _, x := range idxs {
			if x >= len(table) {
				return 0, nil, fmt.Errorf("test %d: final index %d", k, x)
			}
			f.RAM = append(f.RAM, sstEntry{table[x], mem[x]})
		}
		if flags&1 != 0 {
			for x := range f.RAM {
				f.RAM[x].Val = r.u8()
			}
		}
		if r.err != nil {
			return 0, nil, fmt.Errorf("test %d: %w", k, r.err)
		}
	}
	if len(r.b) != 0 {
		return 0, nil, fmt.Errorf("%d trailing bytes", len(r.b))
	}
	return opcode, tests, nil
}

// sstFixture reads and decodes one opcode file, which Git LFS stores. The
// test skips when the file is missing or still an LFS pointer.
func sstFixture(t testing.TB, op int) []sstTest {
	t.Helper()
	name := fmt.Sprintf("%02x.bin", op)
	data, err := os.ReadFile(sstDir + name)
	if os.IsNotExist(err) {
		t.Skipf("%s: not present", name)
	}
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/")) {
		t.Skipf("%s: Git LFS pointer; run git lfs pull", name)
	}
	got, tests, err := sstDecode(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if int(got) != op {
		t.Fatalf("%s: holds opcode %02x", name, got)
	}
	return tests
}

// sstBus serves a flat 64 KiB RAM and records every access.
type sstBus struct {
	mem   [65536]byte
	trace []sstCycle
}

func (b *sstBus) Read(addr uint16) byte {
	v := b.mem[addr]
	b.trace = append(b.trace, sstCycle{addr, v, false})
	return v
}

func (b *sstBus) Write(addr uint16, v byte) {
	b.mem[addr] = v
	b.trace = append(b.trace, sstCycle{addr, v, true})
}

func (b *sstBus) Event(*CPU) {}

func (c sstCycle) String() string {
	if c.Write {
		return fmt.Sprintf("w %04x=%02x", c.Addr, c.Val)
	}
	return fmt.Sprintf("r %04x=%02x", c.Addr, c.Val)
}

func sstTrace(cs []sstCycle) string {
	s := make([]string, len(cs))
	for i, c := range cs {
		s[i] = c.String()
	}
	return strings.Join(s, ", ")
}

func (s *sstState) String() string {
	return fmt.Sprintf("pc=%04x s=%02x a=%02x x=%02x y=%02x p=%02x", s.PC, s.S, s.A, s.X, s.Y, s.P)
}

// sstRun runs one test and returns a description of the differences, or "".
func sstRun(cpu *CPU, bus *sstBus, t *sstTest) (diff string) {
	i := &t.Initial
	for _, e := range i.RAM {
		bus.mem[e.Addr] = e.Val
	}
	bus.trace = bus.trace[:0]
	cpu.PC, cpu.S, cpu.A, cpu.X, cpu.Y, cpu.P = i.PC, i.S, i.A, i.X, i.Y, i.P
	cpu.Cycles, cpu.Jammed = 0, false

	defer func() {
		if r := recover(); r != nil {
			diff = fmt.Sprintf("panic: %v", r)
		}
		for _, e := range i.RAM {
			bus.mem[e.Addr] = 0
		}
		for _, c := range bus.trace {
			bus.mem[c.Addr] = 0
		}
	}()
	cpu.Step()

	var out []string
	want := &t.Final
	got := sstState{cpu.PC, cpu.S, cpu.A, cpu.X, cpu.Y, cpu.P, nil}
	if got.PC != want.PC || got.S != want.S || got.A != want.A || got.X != want.X || got.Y != want.Y || got.P != want.P {
		out = append(out, fmt.Sprintf("registers\n\t got %s\n\twant %s", got.String(), want.String()))
	}
	if !slices.Equal(bus.trace, t.Cycles) {
		n := min(len(bus.trace), len(t.Cycles))
		k := 0
		for k < n && bus.trace[k] == t.Cycles[k] {
			k++
		}
		out = append(out, fmt.Sprintf("bus trace differs at cycle %d (%d cycles, want %d)\n\t got %s\n\twant %s",
			k, len(bus.trace), len(t.Cycles), sstTrace(bus.trace), sstTrace(t.Cycles)))
	}
	var ram []string
	for _, e := range want.RAM {
		if v := bus.mem[e.Addr]; v != e.Val {
			ram = append(ram, fmt.Sprintf("%04x got %02x want %02x", e.Addr, v, e.Val))
		}
	}
	if len(ram) > 0 {
		out = append(out, "RAM "+strings.Join(ram, ", "))
	}
	if cpu.Cycles != uint64(len(t.Cycles)) {
		out = append(out, fmt.Sprintf("Cycles = %d, want %d", cpu.Cycles, len(t.Cycles)))
	}
	if slices.Contains(sstJam[:], t.Cycles[0].Val) && !cpu.Jammed {
		out = append(out, "Jammed not set")
	}
	if len(out) == 0 {
		return ""
	}
	var ini []string
	for _, e := range i.RAM {
		ini = append(ini, fmt.Sprintf("%04x=%02x", e.Addr, e.Val))
	}
	return fmt.Sprintf("initial %s ram %s\n%s", i.String(), strings.Join(ini, " "), strings.Join(out, "\n"))
}

// TestSingleStep runs every opcode file of the SingleStepTests 6502 suite
// against the core: one Step per test, with the bus trace, the registers and
// the listed RAM compared.
func TestSingleStep(t *testing.T) {
	for op := range 256 {
		t.Run(fmt.Sprintf("%02x", op), func(t *testing.T) {
			t.Parallel()
			tests := sstFixture(t, op)
			bus := new(sstBus)
			cpu := New(bus, Model{ANEMagic: sstMagic, LXAMagic: sstMagic})
			for p := range cpu.IO {
				cpu.IO[p] = true
			}
			failed := 0
			for k := range tests {
				diff := sstRun(cpu, bus, &tests[k])
				if diff == "" {
					continue
				}
				failed++
				if failed <= sstMaxReport {
					t.Errorf("test %d: %s", k, diff)
				}
				if strings.HasPrefix(diff, "panic:") {
					t.Fatalf("stopped after a panic at test %d of %d", k, len(tests))
				}
			}
			if failed > 0 {
				t.Errorf("%d of %d tests failed", failed, len(tests))
			}
		})
	}
}

// TestSSTMagic solves the ANE and LXA constants from the data. The result is
// (A|magic)&X&imm for ANE and (A|magic)&imm for LXA. A bit of the magic shows
// where the result bit is one or zero while A has a zero bit under the mask.
func TestSSTMagic(t *testing.T) {
	for _, op := range []int{0x8b, 0xab} {
		t.Run(fmt.Sprintf("%02x", op), func(t *testing.T) {
			var one, zero byte
			for _, tc := range sstFixture(t, op) {
				imm := tc.Cycles[1].Val
				mask := imm
				if op == 0x8b {
					mask &= tc.Initial.X
				}
				free := mask &^ tc.Initial.A
				one |= free & tc.Final.A
				zero |= free &^ tc.Final.A
			}
			if one&zero != 0 {
				t.Fatalf("no constant fits: bits %02x are both one and zero", one&zero)
			}
			if one|zero != 0xff {
				t.Fatalf("data leaves bits %02x of the constant open", ^(one | zero))
			}
			if one != sstMagic {
				t.Fatalf("data implies magic %02x, harness uses %02x", one, sstMagic)
			}
		})
	}
}
