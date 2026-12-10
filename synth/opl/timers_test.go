package opl

import "testing"

// A started timer first overflows 256-N ticks after the write that starts
// it, whatever the phase of that write against the chip reset (C: the
// YM3812 application manual, 3-1-2, gives no tick phase; no reference
// render shows a timer overflow).
func TestTimerCountsFromStartWrite(t *testing.T) {
	for start := uint64(0); start < 2*Timer1Tick; start += 72 {
		ts := NewTimers()
		ts.Write(0x02, 0xF0, start) // 16 ticks
		ts.Write(0x04, 0x01, start)
		want := start + 16*Timer1Tick
		if at, ok := ts.NextIRQ(start); !ok || at != want {
			t.Errorf("start at %d: NextIRQ = %d, %v, want %d", start, at, ok, want)
		}
		if s := ts.Status(want - 1); s != 0 {
			t.Errorf("start at %d: status %#02x one clock before the overflow, want 0", start, s)
		}
		if s := ts.Status(want); s != StatusIRQ|StatusT1 {
			t.Errorf("start at %d: status %#02x at the overflow, want IRQ and FLAG T1", start, s)
		}
	}
}

// Writing $04 with ST1 still 1 leaves the count running; only a change of
// ST1 from 0 to 1 loads the preset (C: the manual's "When this bit is 1,
// the preset value is loaded" leaves rewrites open; no reference render
// shows a timer overflow).
// Stopping and starting again does load it (S: YM3812 application manual,
// 3-1-2 iii).
func TestTimerStartRewriteKeepsCount(t *testing.T) {
	ts := NewTimers()
	ts.Write(0x02, 0xF0, 0)
	ts.Write(0x04, 0x01, 0)
	ts.Write(0x04, 0x01, 5*Timer1Tick)
	if at, _ := ts.NextIRQ(5 * Timer1Tick); at != 16*Timer1Tick {
		t.Errorf("after a rewrite NextIRQ = %d, want %d", at, 16*Timer1Tick)
	}
	ts.Write(0x04, 0x00, 6*Timer1Tick)
	ts.Write(0x04, 0x01, 7*Timer1Tick)
	if at, _ := ts.NextIRQ(7 * Timer1Tick); at != 23*Timer1Tick {
		t.Errorf("after a restart NextIRQ = %d, want %d", at, 23*Timer1Tick)
	}
}

// The status bits outside the timer flags: $06 on the YM3526 and YM3812, 0
// on the YMF262, and the ADPCM flags on the Y8950 (U: the manuals leave
// bits 0 to 4 undefined on the FM-only chips; after a reset ymfm reads $06
// on the YM3526 and YM3812 and 0 on the YMF262, MAME fmopl and AdLibEmu
// read $06 on the YM3812, Nuked OPL3 reads 0).
func TestStatusLowBits(t *testing.T) {
	for _, tc := range []struct {
		v    Variant
		want Status
	}{{YM3526, 0x06}, {YM3812, 0x06}, {YMF262, 0}, {Y8950, 0}} {
		c := New(tc.v)
		if s := c.Status(); s != tc.want {
			t.Errorf("%v: status %#02x after reset, want %#02x", tc.v, s, tc.want)
		}
	}
}
