package sid

import (
	"bytes"
	"context"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
)

// An RSID tune with the C64BASIC flag is a BASIC program: it loads, runs with
// RUN, calls its machine code with SYS and plays through the interrupt it
// installs. The program returns to the READY prompt and the music goes on.
func TestBASICTunePlays(t *testing.T) {
	needROMs(t)
	mod, err := Load(bytes.NewReader(benchRSID(true)), WithSongLengths(nil))
	if err != nil {
		t.Fatal(err)
	}
	src, err := mod.NewSource(context.Background(), 48000)
	if err != nil {
		t.Fatal(err)
	}
	buf := audio.NewBuffer[int32](2, 48000)
	if _, err := src.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, v := range buf[0] {
		sum += float64(v) * float64(v)
	}
	if rms := math.Sqrt(sum / float64(len(buf[0]))); rms < 50 {
		t.Fatalf("rms %.1f: the BASIC tune is silent", rms)
	}
}

// The reset of the original ROMs is not part of the tune: the first second of
// output has sound, not a silent start.
func TestBASICTuneStartsWithoutResetSilence(t *testing.T) {
	needROMs(t)
	mod, err := Load(bytes.NewReader(benchRSID(true)), WithSongLengths(nil))
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPlayer(mod, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.origin < 1_000_000 || p.now != p.origin {
		t.Fatalf("origin %d, now %d: tune time does not start after the ROM reset", p.origin, p.now)
	}
	for p.avail() < 48000/2 {
		p.advance()
	}
	var peak float64
	l, _ := p.take(48000 / 2)
	for _, v := range l {
		peak = math.Max(peak, math.Abs(float64(v)))
	}
	if peak < 100 {
		t.Fatalf("peak %.0f in the first half second: the reset time was rendered as silence", peak)
	}
}

// benchRSID builds an RSID tune whose init starts a CIA 1 timer interrupt
// about 60 times a second. The handler steps the pitch of a triangle voice
// and ends in the KERNAL interrupt routine. With basic set the tune is a
// BASIC program that calls the init routine with SYS.
func benchRSID(basic bool) []byte {
	base, handler, counter := 0x1000, 0x1040, 0x1100
	var prog []byte
	if basic {
		// 10 SYS 2061
		prog = []byte{0x0b, 0x08, 0x0a, 0x00, 0x9e, '2', '0', '6', '1', 0x00, 0x00, 0x00}
		base, handler, counter = 0x080d, 0x0880, 0x0900
	}
	code := []byte{
		0x78,                                  // SEI
		0xa9, byte(handler), 0x8d, 0x14, 0x03, //       IRQ vector
		0xa9, byte(handler >> 8), 0x8d, 0x15, 0x03,
		0xa9, 0x00, 0x8d, 0x05, 0xd4, // attack and decay
		0xa9, 0xf0, 0x8d, 0x06, 0xd4, // sustain
		0xa9, 0x0f, 0x8d, 0x18, 0xd4, // volume
		0xa9, 0x11, 0x8d, 0x04, 0xd4, // triangle, gate on
		0x58, 0x60, // CLI, RTS
	}
	code = append(code, make([]byte, handler-base-len(code))...)
	code = append(code,
		0xee, byte(counter), byte(counter>>8), // INC counter
		0xad, byte(counter), byte(counter>>8), // LDA counter
		0x8d, 0x00, 0xd4, // STA frequency low
		0x8d, 0x01, 0xd4, // STA frequency high
		0x4c, 0x31, 0xea, // JMP $EA31
	)
	hdr := make([]byte, 0x7c)
	copy(hdr, "RSID")
	hdr[5], hdr[7] = 2, 0x7c
	hdr[0x0f], hdr[0x11] = 1, 1
	if basic {
		hdr[0x77] = 2 // C64BASIC; load and init addresses stay 0
		return append(append(append(hdr, 0x01, 0x08), prog...), code...)
	}
	hdr[0x0a], hdr[0x0b] = byte(base>>8), byte(base)
	return append(append(hdr, byte(base), byte(base>>8)), code...)
}

// needROMs skips a test that plays an RSID tune when BEATGLOW_SID_ROMS does
// not name the C64 ROMs, which the package does not ship.
func needROMs(tb testing.TB) {
	tb.Helper()
	if os.Getenv(ROMEnv) == "" {
		tb.Skip("set " + ROMEnv + " to the directory of the C64 ROMs")
	}
}
