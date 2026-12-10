package sid

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/opl"
)

// fmTune builds a PSID v5 tune with one SID whose init routine is code
// followed by RTS. fm sets the FM OPL flag (flags bit 11).
func fmTune(fm bool, code []byte) []byte {
	const load = 0x1000
	code = append(slices.Clone(code), 0x60) // RTS: init.
	play := load + len(code)
	code = append(code, 0x60) // RTS: play.
	h := make([]byte, 0x7C)
	copy(h, "PSID")
	binary.BigEndian.PutUint16(h[4:], 5)
	binary.BigEndian.PutUint16(h[6:], 0x7C)
	binary.BigEndian.PutUint16(h[0x0A:], load)
	binary.BigEndian.PutUint16(h[0x0C:], uint16(play))
	binary.BigEndian.PutUint16(h[0x0E:], 1)
	binary.BigEndian.PutUint16(h[0x10:], 1)
	copy(h[0x16:], "fm")
	if fm {
		binary.BigEndian.PutUint16(h[0x76:], 1<<11)
	}
	h = append(h, load&0xFF, load>>8)
	return append(h, code...)
}

// oplPoke returns 6502 code that writes value to OPL register reg through
// the Sound Expander ports $DF40 (register select) and $DF50 (data).
func oplPoke(regs [][2]byte) []byte {
	var code []byte
	for _, r := range regs {
		code = append(code, 0xA9, r[0], 0x8D, 0x40, 0xDF, 0xA9, r[1], 0x8D, 0x50, 0xDF)
	}
	return code
}

func renderFM(t *testing.T, data []byte, rate, frames int) []int32 {
	t.Helper()
	m, err := Load(bytes.NewReader(data), WithDuration(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(context.Background(), rate)
	if err != nil {
		t.Fatal(err)
	}
	var out []int32
	buf := audio.NewBuffer[int32](2, 4096)
	for len(out) < frames {
		n, err := src.ReadFrames(audio.Buffer[int32]{buf[0][:min(4096, frames-len(out))], buf[1][:min(4096, frames-len(out))]})
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			if buf[0][i] != buf[1][i] {
				t.Fatal("mono FM differs between the channels")
			}
		}
		out = append(out, buf[0][:n]...)
	}
	return out
}

// The YM3812 datasheet's frequency is F-number times the sample rate (the
// 3.579545 MHz master clock over 72) over 2^(20-block). An init routine
// that keys on a pure sine on channel 0 through the Sound Expander ports
// must sound at that pitch.
func TestFMToneHasTheDatasheetPitch(t *testing.T) {
	const fnum, block, rate = 577, 4, 48000
	want := fnum * (opl.ClockHz / 72) / math.Exp2(20-block)
	code := oplPoke([][2]byte{
		{0x20, 0x01}, {0x60, 0x00}, // Modulator: attack rate 0, silent.
		{0x23, 0x21}, {0x43, 0x00}, {0x63, 0xF0}, {0x83, 0x0F}, // Carrier: sustained, full level.
		{0xC0, 0x01}, // Additive: the carrier is a plain sine.
		{0xA0, fnum & 0xFF}, {0xB0, 0x20 | block<<2 | fnum>>8},
	})
	x := renderFM(t, fmTune(true, code), rate, 3*rate)[rate/2:]
	var mean float64
	for _, v := range x {
		mean += float64(v)
	}
	mean /= float64(len(x))
	var first, last float64
	n := 0
	for i := 1; i < len(x); i++ {
		a, b := float64(x[i-1])-mean, float64(x[i])-mean
		if a < 0 && b >= 0 {
			at := float64(i-1) + a/(a-b)
			if n == 0 {
				first = at
			}
			last = at
			n++
		}
	}
	if n < 100 {
		t.Fatalf("%d rising zero crossings, want a tone", n)
	}
	got := float64(n-1) * rate / (last - first)
	if math.Abs(got/want-1) > 1e-4 {
		t.Errorf("pitch %.3f Hz, want %.3f Hz", got, want)
	}
}

// statusCode disables interrupts, as the chip's IRQ output reaches the CPU,
// starts OPL timer 1 with preset $F0 (16 counts of 80 us), reads
// the status register at $DF60 at once into $02, then polls it until bit 7
// (IRQ) is set, counting the polls in $03-$04 (12 cycles each), and stores
// the final status in $05.
var statusCode = append(append([]byte{0x78}, oplPoke([][2]byte{{0x02, 0xF0}, {0x04, 0x80}, {0x04, 0x01}})...),
	0xAD, 0x60, 0xDF, 0x85, 0x02, // LDA $DF60; STA $02
	0xA2, 0x00, 0xA0, 0x00, // LDX #0; LDY #0
	0xE8, 0xD0, 0x01, 0xC8, // loop: INX; BNE +1; INY
	0xAD, 0x60, 0xDF, 0x10, 0xF7, // LDA $DF60; BPL loop
	0x85, 0x05, 0x86, 0x03, 0x84, 0x04, // STA $05; STX $03; STY $04
)

// The status register (YM3812 datasheet: IRQ, FLAG T1, FLAG T2 in bits 7 to
// 5) reads clear until timer 1 overflows and then shows IRQ and FLAG T1.
// Timer 1 at preset $F0 overflows 16 counts of 288 master clocks after its
// start, 1.29 ms or about 1268 PAL cycles; the start falls anywhere within
// a count, so the poll ends between 15 and 16 counts later.
func TestFMStatusShowsTimerExpiry(t *testing.T) {
	m, err := Load(bytes.NewReader(fmTune(true, statusCode)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPlayer(m, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	ram := p.m.RAM()
	if ram[0x02] != 0x00 {
		t.Errorf("status at the start = $%02X, want $00", ram[0x02])
	}
	if ram[0x05] != 0xC0 {
		t.Errorf("status after the overflow = $%02X, want $C0", ram[0x05])
	}
	count := float64(ram[0x03]) + 256*float64(ram[0x04])
	cycles := 12 * count
	perCount := 288 * palClockHz / opl.ClockHz
	if cycles < 15*perCount-12 || cycles > 16*perCount+12 {
		t.Errorf("timer 1 expired after about %.0f cycles, want %.0f to %.0f", cycles, 15*perCount, 16*perCount)
	}
}

const palClockHz = 985248.0

// Without the FM OPL flag $DF00-$DFFF stays open bus: the status poll reads
// $FF at once, and the tune renders as if the writes were not there.
func TestFMPageIsOpenBusWithoutTheFlag(t *testing.T) {
	m, err := Load(bytes.NewReader(fmTune(false, statusCode)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPlayer(m, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.fm != nil {
		t.Fatal("FM device without the flag")
	}
	ram := p.m.RAM()
	if ram[0x02] != 0xFF || ram[0x05] != 0xFF {
		t.Errorf("status reads $%02X and $%02X, want open bus $FF", ram[0x02], ram[0x05])
	}
}

// A tune whose FM chip stays silent renders exactly as the same tune
// without the FM OPL flag: the FM path adds nothing.
func TestSilentFMAddsNothing(t *testing.T) {
	code := []byte{
		0xA9, 0x0F, 0x8D, 0x18, 0xD4, // Volume 15.
		0xA9, 0xF0, 0x8D, 0x06, 0xD4, // Sustain 15.
		0xA9, 0x1D, 0x8D, 0x01, 0xD4, // Frequency high.
		0xA9, 0x11, 0x8D, 0x04, 0xD4, // Triangle, gate on.
	}
	const rate = 44100
	plain := renderFM(t, fmTune(false, code), rate, rate)
	withFM := renderFM(t, fmTune(true, code), rate, rate)
	if !slices.Equal(plain, withFM) {
		t.Error("a silent FM chip changes the output")
	}
}

// A seek forward runs the FM chip through the skipped time, so the tone
// after the seek matches the play-through.
func TestFMSeekMatchesPlayThrough(t *testing.T) {
	const rate = 44100
	code := oplPoke([][2]byte{
		{0x20, 0x01}, {0x60, 0x00},
		{0x23, 0x21}, {0x43, 0x00}, {0x63, 0xF0}, {0x83, 0x0F},
		{0xC0, 0x01}, {0xA0, 0x41}, {0xB0, 0x32},
	})
	data := fmTune(true, code)
	ref := renderFM(t, data, rate, 4*rate)
	m, err := Load(bytes.NewReader(data), WithDuration(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	src, err := m.NewSource(context.Background(), rate)
	if err != nil {
		t.Fatal(err)
	}
	const at = 3 * rate
	if err := src.(audio.FrameSeeker).SeekFrame(at); err != nil {
		t.Fatal(err)
	}
	buf := audio.NewBuffer[int32](2, rate/2)
	if _, err := src.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	var errSum, sig float64
	for i, v := range buf[0] {
		d := float64(v - ref[at+i])
		errSum += d * d
		sig += float64(ref[at+i]) * float64(ref[at+i])
	}
	if errSum > 1e-4*sig+float64(len(buf[0]))*4 {
		t.Errorf("seek error energy %.0f against signal %.0f", errSum, sig)
	}
}

// The Sound Expander wires the chip's IRQ output to the cartridge port IRQ
// line (SFX Sound Expander schematic), so an unmasked timer overflow
// interrupts the CPU. The init routine below waits with interrupts on for
// a handler that sees IRQ in the status register, counts in $06 and resets
// and stops the timer.
func TestFMTimerInterruptsTheCPU(t *testing.T) {
	const load = 0x1000
	ack := oplPoke([][2]byte{{0x04, 0x80}, {0x04, 0x00}})
	head := []byte{0x78, 0xA9, 0x00, 0x85, 0x06} // SEI; LDA #0; STA $06
	vec := 5 + 10 + 30 + 7                       // up to the handler
	h := load + vec
	init := append(head, 0xA9, byte(h), 0x8D, 0x14, 0x03, 0xA9, byte(h>>8), 0x8D, 0x15, 0x03)
	init = append(init, oplPoke([][2]byte{{0x02, 0xF0}, {0x04, 0x80}, {0x04, 0x01}})...)
	init = append(init, 0x58, 0xA5, 0x06, 0xF0, 0xFC, 0x78, 0x60) // CLI; loop: LDA $06; BEQ loop; SEI; RTS
	if len(init) != vec {
		t.Fatalf("handler at offset %d, want %d", len(init), vec)
	}
	handler := []byte{0xAD, 0x60, 0xDF, 0x10, byte(2 + len(ack) + 3), 0xE6, 0x06} // LDA $DF60; BPL other; INC $06
	handler = append(handler, ack...)
	handler = append(handler, 0x4C, 0x81, 0xEA, 0x4C, 0x31, 0xEA) // JMP $EA81; other: JMP $EA31
	m, err := Load(bytes.NewReader(fmTune(true, append(init, handler...))))
	if err != nil {
		t.Fatal(err)
	}
	p, err := newPlayer(m, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := p.m.RAM()[0x06]; n != 1 {
		t.Errorf("FM interrupts handled = %d, want 1", n)
	}
}
