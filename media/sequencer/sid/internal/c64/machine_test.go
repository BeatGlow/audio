package c64

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/vic"
)

const progOrg = 0x0800

// run executes code at progOrg until PC leaves its end.
func run(t testing.TB, m *Machine, code ...byte) {
	t.Helper()
	c := m.CPU()
	copy(c.RAM[progOrg:], code)
	c.PC = progOrg
	end := uint16(progOrg + len(code))
	for n := 0; c.PC != end; n++ {
		if n > 10000 || c.Jammed {
			t.Fatalf("program did not finish, PC=$%04X", c.PC)
		}
		c.Step()
	}
}

func peek(t testing.TB, m *Machine, addr uint16) byte {
	run(t, m, 0xad, byte(addr), byte(addr>>8), 0x8d, 0x00, 0x03)
	return m.RAM()[0x300]
}

func poke(t testing.TB, m *Machine, addr uint16, v byte) {
	run(t, m, 0xa9, v, 0x8d, byte(addr), byte(addr>>8))
}

// quiet returns a machine with interrupts masked.
func quiet(cfg Config) *Machine {
	m := New(cfg)
	m.CPU().P |= mos6510.FlagI
	return m
}

func setPort(t testing.TB, m *Machine, v byte) { poke(t, m, 1, 0x30|v) }

func TestReset(t *testing.T) {
	for _, tc := range []struct {
		std   Standard
		latch uint16
	}{{PAL, 0x4025}, {NTSC, 0x4295}} {
		m := New(Config{Standard: tc.std})
		r := m.RAM()
		if r[0] != 0x2f || r[1] != 0x37 {
			t.Errorf("port = $%02X/$%02X, want $2F/$37", r[0], r[1])
		}
		for i, want := range []uint16{0xea31, 0xfe66, 0xfe47} {
			got := uint16(r[0x314+2*i]) | uint16(r[0x315+2*i])<<8
			if got != want {
				t.Errorf("vector $%04X = $%04X, want $%04X", 0x314+2*i, got, want)
			}
		}
		// The system IRQ repeats every latch+1 cycles.
		c := m.CPU()
		var hits []uint64
		for c.Cycles < 4*uint64(tc.latch) {
			if c.PC == addrIRQ {
				hits = append(hits, c.Cycles)
			}
			c.Step()
		}
		if len(hits) < 3 {
			t.Fatalf("%v: only %d system IRQs", tc.std, len(hits))
		}
		// Entries jitter by up to 2 cycles with the instruction alignment.
		p := int64(tc.latch) + 1
		for i := 1; i < len(hits); i++ {
			d := int64(hits[i]-hits[0]) - int64(i)*p
			if d < -3 || d > 3 {
				t.Errorf("%v: IRQ %d is %d cycles off the %d cycle period", tc.std, i, d, p)
			}
		}
	}
}

func TestBanking(t *testing.T) {
	const (
		ram  = 0x22
		rom  = 0x60 // BASIC and KERNAL stubs
		char = 0x00
	)
	for v := byte(0); v < 8; v++ {
		loram, hiram, charen := v&1 != 0, v&2 != 0, v&4 != 0
		m := quiet(Config{})
		r := m.RAM()
		for _, a := range []int{0xa000, 0xbfff, 0xd800, 0xe000, 0xffff} {
			r[a] = ram
		}
		setPort(t, m, v)
		check := func(addr uint16, want byte, what string) {
			t.Helper()
			if got := peek(t, m, addr); got != want {
				t.Errorf("port %d: $%04X read $%02X, want $%02X (%s)", v, addr, got, want, what)
			}
		}
		pick := func(c bool, a, b byte) byte {
			if c {
				return a
			}
			return b
		}
		check(0xa000, pick(loram && hiram, rom, ram), "BASIC")
		check(0xbfff, pick(loram && hiram, rom, ram), "BASIC")
		check(0xe000, pick(hiram, rom, ram), "KERNAL")
		check(0xffff, pick(hiram, 0xff, ram), "KERNAL vector")
		switch d := loram || hiram; {
		case d && charen:
			check(0xd800, 0xf0, "I/O colour RAM")
		case d:
			check(0xd800, char, "char ROM")
		default:
			check(0xd800, ram, "RAM")
		}
	}
}

func TestWritesUnderROM(t *testing.T) {
	m := quiet(Config{})
	for _, a := range []uint16{0xa000, 0xbfff, 0xe000, 0xfff0} {
		poke(t, m, a, 0x77)
		if m.RAM()[a] != 0x77 {
			t.Errorf("write to $%04X did not reach RAM", a)
		}
		if got := peek(t, m, a); got == 0x77 {
			t.Errorf("$%04X reads RAM with ROM mapped", a)
		}
	}
	// Under the char ROM the write lands in RAM; with I/O it goes to the chip.
	setPort(t, m, 7)
	poke(t, m, 0xd000, 0x55)
	if m.RAM()[0xd000] != 0 {
		t.Error("I/O write leaked into RAM")
	}
	setPort(t, m, 3)
	poke(t, m, 0xd000, 0x55)
	if m.RAM()[0xd000] != 0x55 {
		t.Error("write under char ROM did not reach RAM")
	}
}

func TestIOMirroring(t *testing.T) {
	extra := &RecordSID{}
	hi := &RecordSID{}
	m := quiet(Config{Extra: []SIDMap{{0xd420, extra}, {0xde00, hi}}})
	prim := m.SID().(*RecordSID)

	poke(t, m, 0xd021, 0x05)
	for _, a := range []uint16{0xd021, 0xd061, 0xd3e1} {
		if got := peek(t, m, a); got != 0xf5 {
			t.Errorf("VIC mirror $%04X = $%02X", a, got)
		}
	}

	poke(t, m, 0xd400+0x20*3+4, 0x41) // mirror of reg 4 at $D464
	poke(t, m, 0xd420+1, 0x12)
	poke(t, m, 0xde00+2, 0x34)
	poke(t, m, 0xd7e0, 0x99) // mirror 31 of the primary
	if len(prim.Writes) != 2 || prim.Writes[0].Reg != 4 || prim.Writes[0].Val != 0x41 ||
		prim.Writes[1].Reg != 0 || prim.Writes[1].Val != 0x99 {
		t.Errorf("primary SID writes = %+v", prim.Writes)
	}
	if len(extra.Writes) != 1 || extra.Writes[0].Reg != 1 || extra.Writes[0].Val != 0x12 {
		t.Errorf("extra SID writes = %+v", extra.Writes)
	}
	if len(hi.Writes) != 1 || hi.Writes[0].Reg != 2 || hi.Writes[0].Val != 0x34 {
		t.Errorf("$DE00 SID writes = %+v", hi.Writes)
	}
	if got := peek(t, m, 0xd5ff); got != 0 {
		t.Errorf("SID read = $%02X, want 0", got)
	}

	poke(t, m, 0xd800+0x3ff, 0xab)
	if got := peek(t, m, 0xdbff); got != 0xfb {
		t.Errorf("colour RAM = $%02X, want $FB", got)
	}

	poke(t, m, 0xdc02, 0x3c)
	poke(t, m, 0xdd02, 0xc3)
	for _, tc := range []struct {
		a    uint16
		want byte
	}{{0xdc02, 0x3c}, {0xdc52, 0x3c}, {0xdcf2, 0x3c}, {0xdd02, 0xc3}, {0xddf2, 0xc3}} {
		if got := peek(t, m, tc.a); got != tc.want {
			t.Errorf("CIA mirror $%04X = $%02X, want $%02X", tc.a, got, tc.want)
		}
	}

	if got := peek(t, m, 0xdf00); got != 0xff {
		t.Errorf("open bus = $%02X, want $FF", got)
	}
}

func TestBadExtraSIDPanics(t *testing.T) {
	for _, a := range []uint16{0xd400, 0xd421, 0xd800, 0xdc00} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("no panic for $%04X", a)
				}
			}()
			New(Config{Extra: []SIDMap{{a, &RecordSID{}}}})
		}()
	}
}

const slideEnd = 0x4000

// slide fills RAM after a program of n bytes with NOPs.
func slide(c *mos6510.CPU, n int) {
	for i := progOrg + n; i < slideEnd; i++ {
		c.RAM[i] = 0xea
	}
}

// stepTo steps until PC equals target and returns that cycle.
func stepTo(t testing.TB, c *mos6510.CPU, target uint16, limit uint64) uint64 {
	t.Helper()
	for c.Cycles < limit {
		if c.PC == target {
			return c.Cycles
		}
		c.Step()
	}
	t.Fatalf("PC never reached $%04X", target)
	return 0
}

// expectEntry returns the cycle the first handler instruction runs when the
// line is seen asserted from cycle a: NOPs of 2 cycles start at t0, the first
// NOP starting at or after a polls the line, finishes, then 7 cycles of
// interrupt sequence.
func expectEntry(t0, a uint64) uint64 {
	t := t0
	if a > t0 {
		t += (a - t0 + 1) / 2 * 2
	}
	return t + 2 + 7
}

// timerProgram sets up timer A of the CIA at base with the given latch and
// ends with the start write. It returns the code and the offset of the start
// instruction.
func timerProgram(base uint16, n uint16) (code []byte, startOff int) {
	p := byte(base >> 8)
	code = []byte{0xa9, 0x7f, 0x8d, 0x0d, p} // mask all
	ins := func(b ...byte) { code = append(code, b...) }
	ins(0xad, 0x0d, p)    // LDA ICR: clear flags
	ins(0xa9, 0x00)       // LDA #0
	ins(0x8d, 0x0e, p)    // stop timer A
	ins(0xa9, byte(n))    // LDA #lo
	ins(0x8d, 0x04, p)    // latch lo
	ins(0xa9, byte(n>>8)) // LDA #hi
	ins(0x8d, 0x05, p)    // latch hi
	ins(0xa9, 0x81)       // LDA #$81
	ins(0x8d, 0x0d, p)    // unmask timer A
	if base == 0xdc00 {
		ins(0x58) // CLI before the start so no delay hides the IRQ
	}
	ins(0xa9, 0x01) // LDA #1
	startOff = len(code)
	ins(0x8d, 0x0e, p) // STA CRA: start
	return code, startOff
}

func TestCIA1TimerIRQ(t *testing.T) {
	for _, model := range []CIAModel{CIAOld, CIANew} {
		for _, n := range []uint16{100, 101, 1000} {
			m := quiet(Config{CIA: model})
			c := m.CPU()
			code, off := timerProgram(0xdc00, n)
			copy(c.RAM[progOrg:], code)
			slide(c, len(code))
			c.PC = progOrg
			startAt := uint16(progOrg + off)
			var w uint64
			for c.PC != uint16(progOrg+len(code)) {
				if c.PC == startAt {
					w = c.Cycles + 3 // the write is the 4th cycle
				}
				c.Step()
			}
			t0 := c.Cycles
			// First count in W+3, so the underflow and its flag are in
			// W+2+N; IRQ one cycle later on the 6526 (Lorenz, ICR01).
			a := w + 2 + uint64(n)
			if model == CIAOld {
				a++
			}
			got := stepTo(t, c, addrIRQ, t0+uint64(n)+100)
			if want := expectEntry(t0, a); got != want {
				t.Errorf("model %d n=%d: handler entry at cycle %d, want %d", model, n, got, want)
			}
			// $FF48 ... JMP ($0314) is 29 cycles, then $EA31.
			if at := stepTo(t, c, addrIRQDef, got+100); at != got+29 {
				t.Errorf("$EA31 at +%d, want +29", at-got)
			}
			// LDA $DC0D; JMP $EA81; 22 cycles of restore.
			if at := stepTo(t, c, addrRestIRQ, got+200); at != got+29+7 {
				t.Errorf("$EA81 at +%d, want +36", at-got)
			}
			for range 6 { // PLA TAY PLA TAX PLA RTI
				c.Step()
			}
			if end := uint16(progOrg + len(code)); c.PC < end || c.PC >= slideEnd {
				t.Fatalf("RTI returned to $%04X, outside the slide", c.PC)
			}
			if m.CIA1().IRQ() {
				t.Error("IRQ still asserted after the handler")
			}
		}
	}
}

func TestBRK(t *testing.T) {
	m := quiet(Config{})
	c := m.CPU()
	c.P &^= mos6510.FlagI
	code := []byte{0xa9, 0x00, 0x00, 0xea, 0xa9, 0x42, 0x8d, 0x00, 0x03}
	copy(c.RAM[progOrg:], code)
	c.PC = progOrg
	seen := false
	for c.PC != progOrg+uint16(len(code)) {
		if c.PC == addrBRKDef {
			seen = true
		}
		c.Step()
	}
	if !seen || m.RAM()[0x300] != 0x42 {
		t.Errorf("BRK path: handler %v, result $%02X", seen, m.RAM()[0x300])
	}
}

func TestVICRasterIRQ(t *testing.T) {
	const line = 100
	m := quiet(Config{})
	c := m.CPU()
	// Handler: acknowledge the VIC, then the default handler.
	copy(c.RAM[0x340:], []byte{0xa9, 0x01, 0x8d, 0x19, 0xd0, 0x4c, 0x31, 0xea})
	c.RAM[0x314], c.RAM[0x315] = 0x40, 0x03
	code := []byte{
		0xa9, 0x7f, 0x8d, 0x0d, 0xdc, // mask CIA1
		0xa9, 0x00, 0x8d, 0x0e, 0xdc, // stop its timer
		0xa9, line, 0x8d, 0x12, 0xd0, // raster compare
		0xa9, 0x0f, 0x8d, 0x19, 0xd0, // acknowledge the latched flags
		0xa9, 0x01, 0x8d, 0x1a, 0xd0, // unmask raster IRQ
		0x58, // CLI
	}
	copy(c.RAM[progOrg:], code)
	slide(c, len(code))
	c.PC = progOrg
	for c.PC != uint16(progOrg+len(code)) {
		c.Step()
	}
	t0 := c.Cycles
	a := uint64(line * vic.CyclesPerLinePAL)
	if t0 > a {
		t.Fatal("setup too slow")
	}
	got := stepTo(t, c, addrIRQ, a+100)
	if want := expectEntry(t0, a); got != want {
		t.Errorf("raster IRQ entry at %d, want %d", got, want)
	}
	stepTo(t, c, addrRestIRQ, got+200)
	for range 6 {
		c.Step()
	}
	if m.VIC().IRQ() {
		t.Error("VIC IRQ still asserted after the handler")
	}
	// It comes again one frame later.
	again := stepTo(t, c, addrIRQ, a+2*uint64(vic.FrameCyclesPAL))
	// Alignment with the handler's length decides the last bit or two.
	if next := a + uint64(vic.FrameCyclesPAL); again < next+9 || again > next+11 {
		t.Errorf("second raster IRQ at %d, want %d to %d", again, next+9, next+11)
	}
}

func TestBadLineStall(t *testing.T) {
	m := quiet(Config{})
	c := m.CPU()
	c.RAM[progOrg], c.RAM[progOrg+1], c.RAM[progOrg+2] = 0x4c, progOrg&0xff, progOrg>>8
	c.PC = progOrg
	start := c.Cycles
	m.Write(0xd011, 0x1b) // DEN on, YSCROLL 3
	ref := vic.New(vic.PAL6569)
	ref.Write(0x11, 0x1b, start)

	var steps uint64
	for c.Cycles < start+3*vic.FrameCyclesPAL {
		c.Step()
		steps++
	}
	stolen := c.Cycles - start - 3*steps
	var want uint64
	for cy := start; cy < c.Cycles; cy++ {
		if ref.BA(cy) {
			want++
		}
	}
	if want < 3*25*40 {
		t.Fatalf("reference stole only %d cycles", want)
	}
	if stolen != want {
		t.Errorf("CPU lost %d cycles, VIC reports %d", stolen, want)
	}
}

func TestNMIFromCIA2(t *testing.T) {
	for _, model := range []CIAModel{CIAOld, CIANew} {
		m := quiet(Config{CIA: model})
		c := m.CPU()
		code, off := timerProgram(0xdd00, 200)
		copy(c.RAM[progOrg:], code)
		slide(c, len(code))
		c.PC = progOrg
		var w uint64
		for c.PC != uint16(progOrg+len(code)) {
			if c.PC == uint16(progOrg+off) {
				w = c.Cycles + 3
			}
			c.Step()
		}
		t0 := c.Cycles
		a := w + 2 + 200 // as in TestCIA1TimerIRQ
		if model == CIAOld {
			a++
		}
		got := stepTo(t, c, addrNMI, t0+300)
		if want := expectEntry(t0, a); got != want {
			t.Errorf("model %d: NMI entry at %d, want %d", model, got, want)
		}
		// SEI; JMP ($0318) = 2+5, then $FE47.
		if at := stepTo(t, c, addrNMIDef, got+50); at != got+7 {
			t.Errorf("$FE47 at +%d, want +7", at-got)
		}
		nmis := 0
		for c.Cycles < got+2000 {
			if c.PC == addrNMI {
				nmis++
			}
			c.Step()
		}
		// Timer A is one-shot? No: it repeats, but the ICR read at $FE47
		// acknowledges each one, so every period gives one NMI.
		if nmis == 0 {
			t.Error("no further NMI")
		}
		if c.P&mos6510.FlagI == 0 {
			t.Error("I flag not restored by RTI")
		}
	}
}

func TestCall(t *testing.T) {
	m := quiet(Config{})
	r := m.RAM()
	copy(r[0x900:], []byte{0x8d, 0x01, 0x03, 0x60}) // STA $0301; RTS
	n, err := m.Call(0x900, 0x5a, 1000)
	if err != nil || n != 16 || r[0x301] != 0x5a {
		t.Errorf("Call = %d, %v, result $%02X", n, err, r[0x301])
	}
	copy(r[0x900:], []byte{0x4c, 0x00, 0x09})
	if _, err := m.Call(0x900, 0, 1000); err != ErrLimit {
		t.Errorf("loop: err = %v, want ErrLimit", err)
	}
	r[0x900] = 0x02
	if _, err := m.Call(0x900, 0, 1000); err != ErrJam {
		t.Errorf("jam: err = %v, want ErrJam", err)
	}
}

func TestNTSCAndCPUModel(t *testing.T) {
	cpu := mos6510.Model{Port: true, ANEMagic: 1}
	m := New(Config{Standard: NTSC, CPU: &cpu})
	if m.Clock() != ClockNTSC || m.FrameCycles() != vic.FrameCyclesNTSC || m.CPU().Model.ANEMagic != 1 {
		t.Error("NTSC config not applied")
	}
	if d := DefaultCPUModel(); d.ANEMagic != 0xee || d.LXAMagic != 0xee || !d.Port || d.PortDecay == 0 {
		t.Errorf("default CPU model = %+v", d)
	}
}
