package c64

import (
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

// Tests of the PSID driver. Sources:
//
//   - HVSC SID file format (DOCUMENTS/SID_file_format.txt): startPage and
//     pageLength (+78, +79) give the relocation range; the reserved area
//     $0000-$03FF and the ROM areas $A000-$BFFF and $D000-$FFFF; the bank
//     register "MUST be written for every call" of init and play, with
//     the value from the address (< $A000: $37, < $D000: $36, >= $E000: $35,
//     else $34).
//   - C64 Programmer's Reference Guide, memory map: the 6510 takes IRQ and
//     BRK through $FFFE, NMI through $FFFA, and the KERNAL entries at $FF48
//     and $FE43 jump through ($0314) and ($0318). With HIRAM clear ($01 =
//     $35 or $34) the CPU reads those vectors from RAM.
//   - MOS 6526 data sheet, interrupt control register: a write with bit 7
//     set sets the mask bits that are 1, so $81 enables timer A; a read
//     of it acknowledges the interrupt.
//   - C64 Programmer's Reference Guide, memory map: the KERNAL reset leaves
//     $D011 = $1B, $D016 = $08 and $D018 = $14.
//   - SID file format, startPage: with startPage 0 "the largest free memory
//     range can be determined from the start address and the data length".
//
// Our choices, not the format's: $CF00 for a tune that leaves $C000-$CFFF
// free, else the last page of that range, the lowest of equal ranges, and
// the play stub that restores the $01 of the interrupted code. These match
// black-box runs of libsidplayfp 3.1.2, each with a tone that is heard only
// one way: init runs with interrupts disabled (an init that plays only when
// PHP shows the I flag set); $D418 is $0F before init (a tone gated without
// a write to $D418); the main loop runs with $01 = $37 after an init that
// returns, when the driver calls play (an init that leaves $35 and an IRQ
// vector at $FFFE in RAM is not heard), and with the $01 init left when the
// tune has no play address (heard); an init that changes $0314 keeps its
// handler and play is not called.

const (
	synLoad  = 0x1000
	synPlay  = synLoad + 0x40 // play routine
	synCount = synLoad + 0xf0 // play call counter
	synBank  = synLoad + 0xf1 // $01 that play saw on its last call
	synIFlag = synLoad + 0xf2 // P that init saw
)

// synTune returns a one-song PSID tune at load with the init and play code
// at the start of its body and at offset $40. A play address is used only
// when play is not nil. The body is size bytes long.
func synTune(load uint16, size int, init, play []byte) *psid.File {
	body := make([]byte, size)
	copy(body, init)
	f := &psid.File{Version: 2, LoadAddress: load, InitAddress: load, Songs: 1, StartSong: 1, Body: body}
	if play != nil {
		copy(body[0x40:], play)
		f.PlayAddress = load + 0x40
	}
	return f
}

// countingPlay is a play routine: pre, then it stores $01 at synBank and
// counts the call at synCount, then post and RTS.
func countingPlay(pre, post []byte) []byte {
	code := append([]byte{}, pre...)
	code = append(code,
		0xa5, 0x01, 0x8d, lo8(synBank), hi8(synBank), // LDA $01; STA bank
		0xee, lo8(synCount), hi8(synCount), // INC count
	)
	code = append(code, post...)
	return append(code, 0x60)
}

// scribble overwrites $0334-$0373 with zero, as many tunes do with the
// cassette buffer: LDA #0; LDX #$3F; loop: STA $0334,X; DEX; BPL loop.
var scribble = []byte{0xa9, 0x00, 0xa2, 0x3f, 0x9d, 0x34, 0x03, 0xca, 0x10, 0xfa}

// playSecond starts the tune and runs it for one second of PAL time.
func playSecond(t *testing.T, f *psid.File) *Machine {
	t.Helper()
	base, ok := DriverBase(f)
	if !ok {
		t.Fatal("no driver base")
	}
	m := New(Config{Stub: base})
	if err := StartTune(m, f, 1, 1_000_000); err != nil {
		t.Fatal(err)
	}
	m.Run(m.CPU().Cycles + ClockPAL)
	return m
}

// wantVBICalls checks that play ran once per PAL frame for one second: 50
// frames of 19656 cycles.
func wantVBICalls(t *testing.T, m *Machine) {
	t.Helper()
	if n := m.RAM()[synCount]; n < 49 || n > 51 {
		t.Errorf("play ran %d times in one second, want about 50 (PC $%04X, jammed %v)", n, m.CPU().PC, m.CPU().Jammed)
	}
}

// The relocation range of the header holds the driver, at its first page
// that is RAM under every bank setting and outside the load range.
func TestDriverHonorsRelocationRange(t *testing.T) {
	for _, tc := range []struct {
		name      string
		start, n  uint8
		wantBase  uint16
		loadStart uint16
	}{
		{"plain range", 0x20, 0x10, 0x2000, synLoad},
		{"starts in the reserved area", 0x02, 0x04, 0x0400, synLoad},
		{"starts under BASIC", 0xa0, 0x30, 0xc000, synLoad},
		{"starts in the load range", 0x10, 0x04, 0x1100, synLoad},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := synTune(tc.loadStart, 0x100, []byte{0x60}, countingPlay(scribble, nil))
			f.StartPage, f.PageLength = tc.start, tc.n
			base, ok := DriverBase(f)
			if !ok || base != tc.wantBase {
				t.Fatalf("driver at $%04X (%v), want $%04X", base, ok, tc.wantBase)
			}
			wantVBICalls(t, playSecond(t, f))
		})
	}
}

// Without a relocation range the driver goes to $CF00 when the tune leaves
// $C000-$CFFF free, else to the last page of the largest free range outside
// the load range and the reserved areas, never to the cassette buffer at
// $0334 that tunes use. Worldcup-Skiing II at $8800-$C737 copies data to
// $CF00 in its init and SNK vs CAPCOM at $1000-$A61E keeps work data at
// $C000; Astroids at $0F9C-$1DA4 keeps work data at $9F00.
func TestDriverOutsideLoadRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		load uint16
		size int
		want uint16
	}{
		{"default page", 0x0f9c, 0xe09, 0xcf00},
		{"tune under BASIC", 0x1000, 0x961f, 0xcf00},
		{"tune into $C000", 0x8800, 0x3f38, 0x8700},
		{"tune over $CF00", 0xc000, 0x1000, 0x9f00},
		{"part page in use", 0x9e80, 0x3180, 0x9d00},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := synTune(tc.load, tc.size, []byte{0x60}, nil)
			base, ok := DriverBase(f)
			lo, hi := int(tc.load), int(tc.load)+tc.size
			b := int(base)
			if !ok || b < 0x0400 || b >= 0xa000 && b < 0xc000 || b >= 0xd000 || b < hi && b+driverSize > lo {
				t.Fatalf("driver at $%04X (%v) is reserved or in the load range $%04X-$%04X", base, ok, lo, hi-1)
			}
			if base != tc.want {
				t.Errorf("driver at $%04X, want $%04X", base, tc.want)
			}
		})
	}
	// A play routine that clears $0334-$0373 keeps playing.
	wantVBICalls(t, playSecond(t, synTune(0xc000, 0x1000, []byte{0x60}, countingPlay(scribble, nil))))
}

// loopInit is an init that sets $01 to bank and never returns: after the
// init limit it is the main program, interrupted by the play calls.
func loopInit(bank byte, extra ...byte) []byte {
	code := append([]byte{0xa9, bank, 0x85, 0x01}, extra...) // LDA #bank; STA $01
	at := synLoad + len(code)
	return append(code, 0x4c, byte(at), byte(at>>8)) // JMP *
}

// A main program that banks the KERNAL out ($01 = $35) leaves the CPU
// reading the IRQ vector from RAM. The driver put the KERNAL interrupt code
// and vectors there, so play still runs every frame.
func TestIRQWithKernalBankedOut(t *testing.T) {
	m := playSecond(t, synTune(synLoad, 0x100, loopInit(0x35), countingPlay(nil, nil)))
	wantVBICalls(t, m)
	r := m.RAM()
	if r[1] != 0x35 {
		t.Errorf("$01 = $%02X after play, want the $35 the main program set", r[1])
	}
	for _, v := range []struct {
		addr uint16
		want uint16
	}{{0xfffa, addrNMI}, {0xfffe, addrIRQ}} {
		if got := uint16(r[v.addr]) | uint16(r[v.addr+1])<<8; got != v.want {
			t.Errorf("RAM vector $%04X = $%04X, want $%04X", v.addr, got, v.want)
		}
	}
}

// A main program with all RAM ($01 = $30) hides I/O. The driver still
// programs CIA 1 for one call per frame and acknowledges each interrupt,
// so play runs 50 times a second, not at the reset rate or without end.
func TestPlayTimerWithIOHidden(t *testing.T) {
	wantVBICalls(t, playSecond(t, synTune(synLoad, 0x100, loopInit(0x30), countingPlay(nil, nil))))
}

// The RAM below the KERNAL that the tune loads into stays the tune's.
func TestRAMHandlersSkipLoadRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		load uint16
		size int
		kept []uint16
		set  map[uint16]byte
	}{
		{"tune at $E187-$F3FF", 0xe187, 0xf400 - 0xe187, []uint16{0xea31, 0xea81}, map[uint16]byte{0xfe43: 0x78, 0xff48: 0x48, 0xfffe: 0x48, 0xffff: 0xff}},
		{"tune at $FF00-$FFFF", 0xff00, 0x100, []uint16{0xff48, 0xfffa, 0xfffe}, map[uint16]byte{0xea31: 0xad, 0xfe43: 0x78}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := synTune(tc.load, tc.size, []byte{0x60}, nil)
			for i := 1; i < tc.size; i++ {
				f.Body[i] = 0xa5 // anything but the stub bytes
			}
			base, _ := DriverBase(f)
			m := New(Config{Stub: base})
			if err := StartTune(m, f, 1, 1_000_000); err != nil {
				t.Fatal(err)
			}
			r := m.RAM()
			for _, a := range tc.kept {
				if r[a] != 0xa5 {
					t.Errorf("tune byte at $%04X is $%02X, want $A5", a, r[a])
				}
			}
			for a, want := range tc.set {
				if r[a] != want {
					t.Errorf("$%04X = $%02X, want $%02X", a, r[a], want)
				}
			}
		})
	}
}

// Play runs under the bank of its address on every call, and the $01 of the
// interrupted code comes back after it, whatever play leaves in $01.
func TestPlayStubRestoresBank(t *testing.T) {
	post := []byte{0xa9, 0x30, 0x85, 0x01}                                // LDA #$30; STA $01: all RAM
	f := synTune(synLoad, 0x100, loopInit(0x35), countingPlay(nil, post)) // play at $1040: bank $37
	base, _ := DriverBase(f)
	m := New(Config{Stub: base})
	if err := StartTune(m, f, 1, 1_000_000); err != nil {
		t.Fatal(err)
	}
	c, r := m.CPU(), m.RAM()
	loop := uint16(synLoad + 4)
	end := c.Cycles + ClockPAL
	for c.Cycles < end {
		m.Run(c.Cycles + 1000)
		if c.PC == loop && r[1] != 0x35 {
			t.Fatalf("$01 = $%02X in the main loop after %d calls, want $35", r[1], r[synCount])
		}
	}
	wantVBICalls(t, m)
	if r[synBank] != 0x37 {
		t.Errorf("play saw $01 = $%02X, want $37 for an address below $A000", r[synBank])
	}
}

// After an init that returns, the driver's main loop runs with $01 = $37,
// whatever init left: an IRQ vector the tune put in the RAM at $FFFE is not
// taken. A tune without a play address keeps the $01 of its init, which its
// own interrupt runs under.
func TestMainLoopBankAfterInit(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    *psid.File
		want byte
	}{
		{"play, init leaves $35", synTune(synLoad, 0x100, []byte{0xa9, 0x35, 0x85, 0x01, 0x60}, countingPlay(nil, nil)), 0x37},
		{"no play, init at $C000", synTune(0xc000, 0x100, []byte{0x60}, nil), 0x36},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := DriverBase(tc.f)
			m := New(Config{Stub: base})
			if err := StartTune(m, tc.f, 1, 1_000_000); err != nil {
				t.Fatal(err)
			}
			m.Run(m.CPU().Cycles + ClockPAL/10)
			if got := m.RAM()[1]; got != tc.want {
				t.Errorf("$01 = $%02X in the main loop, want $%02X", got, tc.want)
			}
		})
	}
}

// An init that points $0314 at its own handler keeps it: play is not called.
func TestOwnIRQHandlerKept(t *testing.T) {
	handler := uint16(synLoad + 0x80)
	init := []byte{
		0xa9, byte(handler), 0x8d, 0x14, 0x03, // IRQ vector
		0xa9, byte(handler >> 8), 0x8d, 0x15, 0x03,
		0x60,
	}
	f := synTune(synLoad, 0x100, init, []byte{0x02}) // play: JAM
	copy(f.Body[0x80:], []byte{
		0xee, lo8(synCount), hi8(synCount), // INC count
		0x4c, 0x31, 0xea, // JMP $EA31
	})
	m := playSecond(t, f)
	if m.CPU().Jammed {
		t.Fatalf("play was called: CPU jammed at $%04X", m.CPU().PC)
	}
	if n := m.RAM()[synCount]; n < 40 {
		t.Errorf("the tune's handler ran %d times in one second, want the system interrupts", n)
	}
}

// Before init the SID has full volume and the VIC the registers the KERNAL
// reset leaves: a tune that gates a tone without a write to $D418 is heard,
// and one that polls $D011 for $9B (raster line 256) finds it.
func TestChipsBeforeInit(t *testing.T) {
	init := []byte{0xad, 0x11, 0xd0, 0x8d, lo8(synBank), hi8(synBank), 0x60} // LDA $D011; STA bank; RTS
	f := synTune(synLoad, 0x100, init, nil)
	base, _ := DriverBase(f)
	sid := &RecordSID{}
	m := New(Config{Stub: base, SID: sid})
	if err := StartTune(m, f, 1, 1_000_000); err != nil {
		t.Fatal(err)
	}
	if got := m.RAM()[synBank] & 0x7f; got != 0x1b {
		t.Errorf("$D011 read $%02X in bits 0-6, want $1B", got)
	}
	vol := -1
	for _, w := range sid.Writes {
		if w.Reg == 0x18 {
			vol = int(w.Val)
		}
	}
	if vol != 0x0f {
		t.Errorf("$D418 = %d before init, want $0F", vol)
	}
}

// An init that overwrites the "JMP *" it returns to still leaves the machine
// idling there between play calls.
func TestTrapRewrittenAfterInit(t *testing.T) {
	f := synTune(synLoad, 0x100, nil, countingPlay(nil, nil))
	base, _ := DriverBase(f)
	trap := base + 3
	copy(f.Body, []byte{0xa9, 0x00, 0x8d, byte(trap), byte(trap >> 8), 0x60}) // LDA #0; STA trap; RTS
	m := New(Config{Stub: base})
	if err := StartTune(m, f, 1, 1_000_000); err != nil {
		t.Fatal(err)
	}
	r := m.RAM()
	if got := []byte{r[trap], r[trap+1], r[trap+2]}; got[0] != 0x4c || got[1] != byte(trap) || got[2] != byte(trap>>8) {
		t.Errorf("trap at $%04X holds % X, want JMP $%04X", trap, got, trap)
	}
	m.Run(m.CPU().Cycles + ClockPAL)
	wantVBICalls(t, m)
}

// An init that masks every CIA 1 interrupt does not stop the vertical blank
// play calls the driver makes with timer A.
func TestVBITimerUnmasked(t *testing.T) {
	init := []byte{0xa9, 0x7f, 0x8d, 0x0d, 0xdc, 0x60} // LDA #$7F; STA $DC0D; RTS
	wantVBICalls(t, playSecond(t, synTune(synLoad, 0x100, init, countingPlay(nil, nil))))
}

// Init starts with interrupts disabled; play runs from interrupts after it.
func TestInitRunsWithInterruptsDisabled(t *testing.T) {
	init := []byte{0x08, 0x68, 0x8d, lo8(synIFlag), hi8(synIFlag), 0x60} // PHP; PLA; STA p; RTS
	m := playSecond(t, synTune(synLoad, 0x100, init, countingPlay(nil, nil)))
	if p := m.RAM()[synIFlag]; p&mos6510.FlagI == 0 {
		t.Errorf("init saw P = $%02X, want the I flag set", p)
	}
	wantVBICalls(t, m)
}

// A main program that banks the KERNAL out and puts its own code in the RAM
// below it, over $EA31 and $EA81, still gets its play calls: the play stub ends
// the interrupt itself.
func TestPlayStubOwnsInterruptExit(t *testing.T) {
	init := loopInit(0x35,
		0xa9, 0x02, // LDA #$02: a JAM opcode
		0x8d, 0x31, 0xea, // STA $EA31
		0x8d, 0x81, 0xea, // STA $EA81
	)
	wantVBICalls(t, playSecond(t, synTune(synLoad, 0x100, init, countingPlay(nil, nil))))
}

// An RSID init that is still running as the main program when the init limit
// passes keeps the I flag it set: interrupts stay off until it clears it.
func TestRSIDMainProgramKeepsIFlag(t *testing.T) {
	jam := uint16(synLoad + 0x80)
	init := []byte{
		0x78,                              // SEI
		0xa9, byte(jam), 0x8d, 0x14, 0x03, // IRQ vector -> JAM, not ready
		0xa9, byte(jam >> 8), 0x8d, 0x15, 0x03,
		0x4c, lo8(synLoad + 11), hi8(synLoad + 11), // JMP *
	}
	f := synTune(0x1000, 0x100, init, nil)
	f.RSID = true
	f.Body[0x80] = 0x02 // JAM
	base, _ := DriverBase(f)
	m := New(Config{Stub: base})
	if err := StartTune(m, f, 1, ClockPAL/10); err != nil {
		t.Fatal(err)
	}
	m.Run(m.CPU().Cycles + ClockPAL)
	if c := m.CPU(); c.Jammed {
		t.Fatalf("an interrupt was taken with I set by the main program: jammed at $%04X", c.PC)
	}
}
