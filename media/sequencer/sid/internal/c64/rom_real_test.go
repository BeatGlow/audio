package c64

import (
	"os"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

// screenText returns the screen RAM at $0400 as text, one row per line.
func screenText(m *Machine) string {
	var b strings.Builder
	for r := 0; r < 25; r++ {
		for c := 0; c < 40; c++ {
			ch := m.RAM()[0x400+r*40+c]
			switch {
			case ch == 0x20 || ch == 0:
				b.WriteByte(' ')
			case ch < 0x20:
				b.WriteByte(ch + 0x40) // screen code to ASCII for letters
			case ch < 0x60:
				b.WriteByte(ch)
			default:
				b.WriteByte('?')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// The real KERNAL reset vector leads to the BASIC READY prompt, with the
// system IRQ on its default vector, on both standards.
func TestOriginalResetReachesReady(t *testing.T) {
	for _, std := range []Standard{PAL, NTSC} {
		m := New(Config{Standard: std, ROM: ROMOriginal, Images: testROMs(t)})
		text := screenText(m)
		for _, want := range []string{"**** COMMODORE 64 BASIC V2 ****", "64K RAM SYSTEM  38911 BASIC BYTES FREE", "READY."} {
			if !strings.Contains(text, want) {
				t.Errorf("%v: screen lacks %q:\n%s", std, want, text)
			}
		}
		r := m.RAM()
		if vec := uint16(r[0x314]) | uint16(r[0x315])<<8; vec != 0xea31 {
			t.Errorf("%v: IRQ vector $%04X, want $EA31", std, vec)
		}
		if c := m.CPU().Cycles; c < 1_000_000 || c > 4_000_000 {
			t.Errorf("%v: reset took %d cycles, outside the 1M to 4M the ROM needs", std, c)
		}
	}
}

// With the ROM set to the originals, the banking maps their bytes.
func TestOriginalROMBanking(t *testing.T) {
	for v := byte(0); v < 8; v++ {
		loram, hiram, charen := v&1 != 0, v&2 != 0, v&4 != 0
		roms := testROMs(t)
		m := quiet(Config{ROM: ROMOriginal, Images: roms})
		r := m.RAM()
		addrs := []uint16{0xa000, 0xa123, 0xbfff, 0xd000, 0xd7ff, 0xe000, 0xfce2, 0xfffc, 0xffff}
		for _, a := range addrs {
			r[a] = 0x5a ^ byte(a)
		}
		setPort(t, m, v)
		for _, a := range addrs {
			want := r[a]
			switch {
			case a < 0xc000 && loram && hiram:
				want = roms.Basic[a-0xa000]
			case a >= 0xe000 && hiram:
				want = roms.Kernal[a-0xe000]
			case a >= 0xd000 && a < 0xe000 && (loram || hiram) && !charen:
				want = roms.Char[a-0xd000]
			case a >= 0xd000 && a < 0xe000 && (loram || hiram):
				continue // I/O, not ROM
			}
			if got := peek(t, m, a); got != want {
				t.Errorf("port %d: $%04X reads $%02X, want $%02X", v, a, got, want)
			}
		}
	}
}

// A BASIC program starts with RUN, finds the subtune in the A register of
// SYS and reaches its machine code.
func TestBASICTuneRuns(t *testing.T) {
	// 10 SYS 2061, then machine code that stores A in SID register 14 and
	// starts voice 1 on a sawtooth.
	f := basicTune()
	for _, song := range []int{1, 3} {
		rec := &RecordSID{}
		m := New(Config{ROM: ROMOriginal, Images: testROMs(t), SID: rec})
		if err := StartTune(m, f, song, 1_000_000); err != nil {
			t.Fatal(err)
		}
		m.Run(m.CPU().Cycles + 3*ClockPAL/10)
		var gate, subtune bool
		for _, w := range rec.Writes {
			if w.Reg == 0x0e {
				subtune = w.Val == byte(song-1)
			}
			if w.Reg == 0x04 && w.Val == 0x21 {
				gate = true
			}
		}
		if !gate || !subtune {
			t.Errorf("song %d: gate %v, subtune register %v, writes %v", song, gate, subtune, rec.Writes)
		}
	}
}

func TestBASICNeedsOriginalROM(t *testing.T) {
	f := &psid.File{RSID: true, C64BASIC: true, LoadAddress: 0x0801, Body: []byte{0, 0, 0}}
	if err := StartTune(New(Config{}), f, 1, 1000); err != ErrNeedROM {
		t.Errorf("got %v, want ErrNeedROM", err)
	}
}

// basicTune is the small BASIC program of TestBASICTuneRuns.
func basicTune() *psid.File {
	prog := []byte{
		0x0b, 0x08, 0x0a, 0x00, 0x9e, '2', '0', '6', '1', 0x00, 0x00, 0x00,
		0x8d, 0x0e, 0xd4,
		0xa9, 0x0f, 0x8d, 0x18, 0xd4,
		0xa9, 0xf0, 0x8d, 0x06, 0xd4,
		0xa9, 0x21, 0x8d, 0x04, 0xd4,
		0x4c, 0x1f, 0x08,
	}
	return &psid.File{RSID: true, C64BASIC: true, LoadAddress: 0x0801, Body: prog}
}

// BenchmarkReset measures building a machine: the stub reset and the
// original KERNAL reset up to the READY prompt.
func BenchmarkReset(b *testing.B) {
	for _, tc := range []struct {
		name string
		rom  ROMSet
	}{{"stub", ROMStub}, {"original", ROMOriginal}} {
		b.Run(tc.name, func(b *testing.B) {
			var imgs *ROMImages
			if tc.rom == ROMOriginal {
				imgs = testROMs(b)
			}
			b.ReportAllocs()
			for range b.N {
				New(Config{ROM: tc.rom, Images: imgs})
			}
		})
	}
	// The first machine of a kind runs the reset; the others copy it.
	b.Run("original-cold", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			resetMu.Lock()
			clear(resetCache)
			resetMu.Unlock()
			New(Config{ROM: ROMOriginal, Images: testROMs(b)})
		}
	})
}

// BenchmarkBASICStart measures a machine from reset to the first SID write of
// a BASIC program.
func BenchmarkBASICStart(b *testing.B) {
	f := basicTune()
	b.ReportAllocs()
	for range b.N {
		rec := &RecordSID{}
		m := New(Config{ROM: ROMOriginal, Images: testROMs(b), SID: rec})
		if err := StartTune(m, f, 1, 1_000_000); err != nil {
			b.Fatal(err)
		}
		for len(rec.Writes) == 0 {
			m.Run(m.CPU().Cycles + 20000)
		}
	}
}

// A machine built from the saved reset state behaves like one that ran the
// reset: same state, same SID writes afterwards.
func TestSavedResetMatchesFreshReset(t *testing.T) {
	cfg := Config{ROM: ROMOriginal, Images: testROMs(t)}
	resetMu.Lock()
	clear(resetCache)
	resetMu.Unlock()
	ra, rb := &RecordSID{}, &RecordSID{}
	ca, cb := cfg, cfg
	ca.SID, cb.SID = ra, rb
	a := New(ca) // runs the reset and saves it
	b := New(cb) // restores the saved state
	if a.CPU().Cycles != b.CPU().Cycles || a.CPU().PC != b.CPU().PC || *a.RAM() != *b.RAM() {
		t.Fatalf("state differs: cycles %d/%d PC $%04X/$%04X", a.CPU().Cycles, b.CPU().Cycles, a.CPU().PC, b.CPU().PC)
	}
	// The reset itself writes the SID once; the copy skips that.
	ra.Writes = nil
	f := basicTune()
	for _, m := range []*Machine{a, b} {
		if err := StartTune(m, f, 2, 1_000_000); err != nil {
			t.Fatal(err)
		}
		m.Run(m.CPU().Cycles + ClockPAL/2)
	}
	if len(ra.Writes) == 0 || len(ra.Writes) != len(rb.Writes) {
		t.Fatalf("writes %d and %d", len(ra.Writes), len(rb.Writes))
	}
	for i := range ra.Writes {
		if ra.Writes[i] != rb.Writes[i] {
			t.Fatalf("write %d: %v and %v", i, ra.Writes[i], rb.Writes[i])
		}
	}
	if *a.RAM() != *b.RAM() || a.CPU().Cycles != b.CPU().Cycles {
		t.Error("state differs after running")
	}
}

// irqBASICTune is a BASIC program that calls machine code which starts an
// interrupt handler and returns to BASIC. The handler writes a counter to
// the SID and ends in the KERNAL handler, so the machine waits at the READY
// prompt between interrupts.
func irqBASICTune() *psid.File {
	prog := []byte{0x0b, 0x08, 0x0a, 0x00, 0x9e, '2', '0', '6', '1', 0x00, 0x00, 0x00}
	code := []byte{
		0x78,       // SEI
		0xa9, 0x80, // handler low
		0x8d, 0x14, 0x03,
		0xa9, 0x08, // handler high
		0x8d, 0x15, 0x03,
		0x58, 0x60, // CLI, RTS
	}
	code = append(code, make([]byte, 0x0880-0x080d-len(code))...)
	code = append(code,
		0xee, 0x00, 0x09, // INC $0900
		0xad, 0x00, 0x09, // LDA $0900
		0x8d, 0x00, 0xd4, // STA $D400
		0x4c, 0x31, 0xea, // JMP $EA31
	)
	return &psid.File{RSID: true, C64BASIC: true, LoadAddress: 0x0801, Body: append(prog, code...)}
}

// Skipping the keyboard wait loop gives the same SID writes, to the cycle,
// as stepping every instruction.
func TestKeyWaitSkipIsExact(t *testing.T) {
	f := irqBASICTune()
	run := func(skip bool) ([]SIDWrite, *Machine) {
		rec := &RecordSID{}
		m := New(Config{ROM: ROMOriginal, Images: testROMs(t), SID: rec})
		rec.Writes = nil // the reset's own
		if err := StartTune(m, f, 1, 1_000_000); err != nil {
			t.Fatal(err)
		}
		end := m.CPU().Cycles + 2*ClockPAL
		if skip {
			m.Run(end)
		} else {
			for m.CPU().Cycles < end {
				m.CPU().Step()
			}
		}
		return rec.Writes, m
	}
	a, _ := run(true)
	b, _ := run(false)
	if len(a) < 100 {
		t.Fatalf("only %d SID writes: the interrupt handler did not run", len(a))
	}
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			t.Fatalf("write %d: skipping %v, stepping %v", i, a[i], b[i])
		}
	}
	if d := len(a) - len(b); d < -1 || d > 1 {
		t.Errorf("%d and %d writes", len(a), len(b))
	}
}

// BenchmarkReadyIdle runs one second of an interrupt driven BASIC tune that
// has returned to the READY prompt, with and without the keyboard wait loop
// skip. The speed metric is seconds of machine time per second of CPU time.
func BenchmarkReadyIdle(b *testing.B) {
	f := irqBASICTune()
	for _, skip := range []bool{false, true} {
		name := "step"
		if skip {
			name = "skip"
		}
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				m := New(Config{ROM: ROMOriginal, Images: testROMs(b), StepKeyWait: !skip})
				if err := StartTune(m, f, 1, 1_000_000); err != nil {
					b.Fatal(err)
				}
				m.Run(m.CPU().Cycles + ClockPAL)
			}
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

// testROMs returns the ROM images in the directory BEATGLOW_SID_ROMS names
// and skips the test without it. The package does not ship the ROMs.
func testROMs(tb testing.TB) *ROMImages {
	tb.Helper()
	dir := os.Getenv("BEATGLOW_SID_ROMS")
	if dir == "" {
		tb.Skip("set BEATGLOW_SID_ROMS to the directory of the C64 ROMs")
	}
	r, err := LoadROMDir(dir)
	if err != nil {
		tb.Fatal(err)
	}
	return r
}
