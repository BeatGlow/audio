package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
)

// File format, version 1. All integers are little-endian.
//
//	header   magic "SS65", version u8 (1), opcode u8, count u16, rawLen u32
//	payload  DEFLATE stream (RFC 1951) of rawLen bytes: count test records
//
// A test record:
//
//	mask     u8   bit 0 to 5: the final pc, s, a, x, y, p differ from the
//	              initial value and follow; unset bits equal the initial
//	              value. Bits 6 and 7: final RAM order (see below).
//	flags    u8   bit 0: final RAM values follow explicitly
//	initial  pc u16, s u8, a u8, x u8, y u8, p u8
//	final    the registers selected by mask, in the order pc (u16), s, a,
//	         x, y, p
//	ram      n u8, then n entries of address code and value u8. These are
//	         the initial RAM pairs in file order.
//	extra    n u8, then n address codes: addresses that appear only in the
//	         final RAM list, in ascending order.
//	cycles   n u8, then per cycle one byte: index, bit 6 explicit value,
//	         bit 7 write. The index selects an address of the table (the
//	         ram entries, then the extras), so the bus trace repeats the
//	         RAM list instead of spelling out addresses. A value byte
//	         follows only when explicit is set; otherwise the value is what
//	         the table address holds at that cycle: the initial value,
//	         updated by earlier writes of the trace.
//	order    only for order 2: one u8 table index per final entry.
//	values   only when flags bit 0: one u8 per final entry, in final order.
//
// The table is the set of addresses of the final RAM list, which must
// include every initial address. Final RAM order (mask bits 6 and 7) is 0 for
// ascending addresses, 1 for the initial order followed by the extras, and 2
// for an explicit permutation. Without flags bit 0 the final values are the
// table values after the last cycle.
//
// An address code is one byte: 0 to 7 is pc+code, 8 to 13 is $FFFA plus
// code-8 (the vectors), 16 to 31 is the stack address $0100 + (s+code-24)
// modulo 256, and 255 is followed by the address as u16. pc and s are those
// of the initial state.

const (
	magic   = "SS65"
	version = 1

	headerSize = 4 + 1 + 1 + 2 + 4

	maxTable = 64 // cycle index has 6 bits

	codeVector = 8
	codeStack  = 16
	codeRaw    = 255
)

// Entry is a RAM address and value.
type Entry struct {
	Addr uint16
	Val  byte
}

// State is the processor and the listed RAM of a test.
type State struct {
	PC            uint16
	S, A, X, Y, P byte
	RAM           []Entry
}

// Cycle is one bus operation.
type Cycle struct {
	Addr  uint16
	Val   byte
	Write bool
}

// Test is one single-instruction test.
type Test struct {
	Initial, Final State
	Cycles         []Cycle
}

func addrCode(pc uint16, s byte, addr uint16) (code byte, ok bool) {
	if d := addr - pc; d < 8 {
		return byte(d), true
	}
	if addr >= 0xfffa && addr <= 0xffff {
		return byte(codeVector + addr - 0xfffa), true
	}
	if addr>>8 == 1 {
		if d := (byte(addr) - s + 8) & 0xff; d < 16 {
			return byte(codeStack + d), true
		}
	}
	return 0, false
}

func putAddr(b []byte, pc uint16, s byte, addr uint16) []byte {
	if code, ok := addrCode(pc, s, addr); ok {
		return append(b, code)
	}
	return binary.LittleEndian.AppendUint16(append(b, codeRaw), addr)
}

// table returns the table of a test: the initial addresses, then the sorted
// extras.
func (t *Test) table() ([]uint16, error) {
	var addrs []uint16
	seen := map[uint16]bool{}
	for _, e := range t.Initial.RAM {
		if seen[e.Addr] {
			return nil, fmt.Errorf("duplicate initial address %#04x", e.Addr)
		}
		seen[e.Addr] = true
		addrs = append(addrs, e.Addr)
	}
	final := map[uint16]bool{}
	var extra []uint16
	for _, e := range t.Final.RAM {
		if final[e.Addr] {
			return nil, fmt.Errorf("duplicate final address %#04x", e.Addr)
		}
		final[e.Addr] = true
		if !seen[e.Addr] {
			extra = append(extra, e.Addr)
		}
	}
	for _, a := range addrs {
		if !final[a] {
			return nil, fmt.Errorf("initial address %#04x missing from final RAM", a)
		}
	}
	slices.Sort(extra)
	addrs = append(addrs, extra...)
	if len(addrs) > maxTable {
		return nil, fmt.Errorf("%d table addresses", len(addrs))
	}
	return addrs, nil
}

func appendTest(b []byte, t *Test) ([]byte, error) {
	table, err := t.table()
	if err != nil {
		return nil, err
	}
	nInit := len(t.Initial.RAM)
	index := map[uint16]int{}
	for i, a := range table {
		index[a] = i
	}
	i, f := &t.Initial, &t.Final

	// Final RAM order.
	finalAddrs := make([]uint16, len(f.RAM))
	for k, e := range f.RAM {
		finalAddrs[k] = e.Addr
	}
	var order byte
	switch {
	case slices.IsSorted(finalAddrs):
		order = 0
	case slices.Equal(finalAddrs, table):
		order = 1
	default:
		order = 2
	}

	// Replay the trace over the table.
	mem := make([]byte, len(table))
	for k, e := range i.RAM {
		mem[k] = e.Val
	}
	var cyc []byte
	for _, c := range t.Cycles {
		idx, ok := index[c.Addr]
		if !ok {
			return nil, fmt.Errorf("cycle address %#04x not in the RAM lists", c.Addr)
		}
		cb := byte(idx)
		if c.Write {
			cb |= 0x80
		}
		if mem[idx] != c.Val {
			cb |= 0x40
		}
		cyc = append(cyc, cb)
		if cb&0x40 != 0 {
			cyc = append(cyc, c.Val)
		}
		if c.Write {
			mem[idx] = c.Val
		}
	}
	explicit := false
	for _, e := range f.RAM {
		if mem[index[e.Addr]] != e.Val {
			explicit = true
		}
	}
	if len(t.Cycles) > 255 {
		return nil, errors.New("too many cycles")
	}

	mask := order << 6
	regs := [...]struct {
		a, b uint16
	}{{i.PC, f.PC}, {uint16(i.S), uint16(f.S)}, {uint16(i.A), uint16(f.A)}, {uint16(i.X), uint16(f.X)}, {uint16(i.Y), uint16(f.Y)}, {uint16(i.P), uint16(f.P)}}
	for k, r := range regs {
		if r.a != r.b {
			mask |= 1 << k
		}
	}
	var flags byte
	if explicit {
		flags = 1
	}
	b = append(b, mask, flags)
	b = binary.LittleEndian.AppendUint16(b, i.PC)
	b = append(b, i.S, i.A, i.X, i.Y, i.P)
	for k, r := range regs {
		if mask&(1<<k) == 0 {
			continue
		}
		if k == 0 {
			b = binary.LittleEndian.AppendUint16(b, r.b)
		} else {
			b = append(b, byte(r.b))
		}
	}
	b = append(b, byte(nInit))
	for _, e := range i.RAM {
		b = putAddr(b, i.PC, i.S, e.Addr)
		b = append(b, e.Val)
	}
	b = append(b, byte(len(table)-nInit))
	for _, a := range table[nInit:] {
		b = putAddr(b, i.PC, i.S, a)
	}
	b = append(b, byte(len(t.Cycles)))
	b = append(b, cyc...)
	if order == 2 {
		for _, e := range f.RAM {
			b = append(b, byte(index[e.Addr]))
		}
	}
	if explicit {
		for _, e := range f.RAM {
			b = append(b, e.Val)
		}
	}
	return b, nil
}

// Encode returns the file of an opcode. The output is deterministic.
func Encode(opcode byte, tests []Test) ([]byte, error) {
	var raw []byte
	for k := range tests {
		var err error
		if raw, err = appendTest(raw, &tests[k]); err != nil {
			return nil, fmt.Errorf("test %d: %w", k, err)
		}
	}
	if len(tests) > 0xffff {
		return nil, errors.New("too many tests")
	}
	out := append([]byte(magic), version, opcode)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(tests)))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(raw)))
	var z bytes.Buffer
	w, err := flate.NewWriter(&z, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return append(out, z.Bytes()...), nil
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) u8() byte {
	if len(r.b) < 1 {
		r.err = io.ErrUnexpectedEOF
		return 0
	}
	v := r.b[0]
	r.b = r.b[1:]
	return v
}

func (r *reader) u16() uint16 {
	if len(r.b) < 2 {
		r.err = io.ErrUnexpectedEOF
		r.b = nil
		return 0
	}
	v := binary.LittleEndian.Uint16(r.b)
	r.b = r.b[2:]
	return v
}

func (r *reader) addr(pc uint16, s byte) uint16 {
	switch code := r.u8(); {
	case code < 8:
		return pc + uint16(code)
	case code >= codeVector && code < codeVector+6:
		return 0xfffa + uint16(code-codeVector)
	case code >= codeStack && code < codeStack+16:
		return 0x100 | uint16(s+code-codeStack-8)
	case code == codeRaw:
		return r.u16()
	default:
		r.err = fmt.Errorf("bad address code %d", code)
		return 0
	}
}

// Decode parses the file of an opcode.
func Decode(data []byte) (opcode byte, tests []Test, err error) {
	if len(data) < headerSize || string(data[:4]) != magic {
		return 0, nil, errors.New("not an sst6502 file")
	}
	if data[4] != version {
		return 0, nil, fmt.Errorf("unsupported version %d", data[4])
	}
	opcode = data[5]
	count := int(binary.LittleEndian.Uint16(data[6:]))
	rawLen := int(binary.LittleEndian.Uint32(data[8:]))
	raw := make([]byte, rawLen)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(data[headerSize:])), raw); err != nil {
		return 0, nil, err
	}
	r := &reader{b: raw}
	tests = make([]Test, count)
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
		n := int(r.u8())
		var table []uint16
		var mem []byte
		for range n {
			a := r.addr(i.PC, i.S)
			v := r.u8()
			i.RAM = append(i.RAM, Entry{a, v})
			table = append(table, a)
			mem = append(mem, v)
		}
		var extra []uint16
		for range int(r.u8()) {
			extra = append(extra, r.addr(i.PC, i.S))
		}
		table = append(table, extra...)
		mem = append(mem, make([]byte, len(extra))...)
		for range int(r.u8()) {
			cb := r.u8()
			idx := int(cb & 0x3f)
			if idx >= len(table) {
				return 0, nil, fmt.Errorf("test %d: cycle index %d", k, idx)
			}
			c := Cycle{Addr: table[idx], Val: mem[idx], Write: cb&0x80 != 0}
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
		case 0:
			for k := range table {
				idxs = append(idxs, k)
			}
			slices.SortFunc(idxs, func(a, b int) int { return int(table[a]) - int(table[b]) })
		case 1:
			for k := range table {
				idxs = append(idxs, k)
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
			f.RAM = append(f.RAM, Entry{table[x], mem[x]})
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
