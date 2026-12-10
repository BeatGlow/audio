package scan

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

// rsidTune builds an RSID tune whose init starts a CIA 1 timer interrupt every
// n cycles. The handler plays a changing note for 150 interrupts and then sets
// the master volume to 0.
func rsidTune(t *testing.T, n uint16) *psid.File {
	t.Helper()
	const handler = 0x1040
	code := []byte{
		0x78,                                   // SEI
		0xa9, handler & 0xff, 0x8d, 0x14, 0x03, //       IRQ vector
		0xa9, handler >> 8, 0x8d, 0x15, 0x03,
		0xa9, 0x7f, 0x8d, 0x0d, 0xdc, //                 CIA 1 interrupts off
		0xa9, byte(n), 0x8d, 0x04, 0xdc, //              timer A latch
		0xa9, byte(n >> 8), 0x8d, 0x05, 0xdc,
		0xa9, 0x00, 0x8d, 0x05, 0xd4, //                 attack and decay
		0xa9, 0xf0, 0x8d, 0x06, 0xd4, //                 sustain
		0xa9, 0x0f, 0x8d, 0x18, 0xd4, //                 volume
		0xa9, 0x11, 0x8d, 0x04, 0xd4, //                 triangle, gate on
		0xa9, 0x00, 0x8d, 0x00, 0x11, //                 counter = 0
		0xa9, 0x81, 0x8d, 0x0d, 0xdc, //                 timer A interrupt on
		0xa9, 0x11, 0x8d, 0x0e, 0xdc, //                 start the timer
		0x58, 0x60, //                                   CLI, RTS
	}
	code = append(code, make([]byte, handler-0x1000-len(code))...)
	code = append(code,
		0xee, 0x00, 0x11, //       INC counter
		0xad, 0x00, 0x11, //       LDA counter
		0x8d, 0x00, 0xd4, //       STA frequency low
		0xc9, 150, //              CMP #150
		0x90, 0x07, //             BCC note
		0xa9, 0x00, 0x8d, 0x18, 0xd4, // volume 0
		0xf0, 0x03, //             BEQ done
		0x8d, 0x01, 0xd4, //       STA frequency high
		0x4c, 0x31, 0xea, //       JMP $EA31
	)
	hdr := make([]byte, 0x7c)
	copy(hdr, "RSID")
	hdr[5], hdr[7] = 2, 0x7c
	hdr[0x0a], hdr[0x0b] = 0x10, 0x00 // init $1000
	hdr[0x0f], hdr[0x11] = 1, 1       // one song, start song 1
	f, err := psid.Parse(append(append(hdr, 0x00, 0x10), code...))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// An RSID tune installs its own interrupt and has no play address. The
// stepper takes its slices from the interrupt cadence, so the scan finds the
// silence where the tune sets the volume to 0 whatever the interrupt rate.
func TestRSIDIsSteppedByItsInterrupts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cycles uint16
	}{
		{"near frame rate", 16421},
		{"slower than a frame", 40000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := NewTuneStepper(rsidTune(t, tc.cycles), 1, testROMs(t))
			if err != nil {
				t.Fatal(err)
			}
			if !st.Cadent() {
				t.Fatal("no interrupt cadence found")
			}
			res := Scan(context.Background(), st, Config{})
			if res.Kind != Silence || res.Err != nil {
				t.Fatalf("result %+v, want silence", res)
			}
			// 150 interrupts play, the 151st mutes; init takes a few cycles.
			want := time.Duration(150) * time.Second * time.Duration(tc.cycles) / 985248
			near(t, "length", res.Length, want, 2*time.Duration(tc.cycles)*time.Second/985248)
		})
	}
}

// testROMs returns the ROM images in the directory BEATGLOW_SID_ROMS names
// and skips the test without it. The package does not ship the ROMs.
func testROMs(tb testing.TB) *c64.ROMImages {
	tb.Helper()
	dir := os.Getenv("BEATGLOW_SID_ROMS")
	if dir == "" {
		tb.Skip("set BEATGLOW_SID_ROMS to the directory of the C64 ROMs")
	}
	r, err := c64.LoadROMDir(dir)
	if err != nil {
		tb.Fatal(err)
	}
	return r
}
