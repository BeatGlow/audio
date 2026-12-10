package sid

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/c64"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
)

// Whole-tune comparison against the reference, gated like the other
// reference tests. The tune is played by the C64 model with a recording SID,
// and the recorded writes drive both chips cycle for cycle.

const tunePlayStub = 0x0340

// tuneLog plays a PSID or RSID file for the given number of PAL cycles and
// returns the SID writes of the first SID.
func tuneLog(t testing.TB, path string, cycles uint64) *refLog {
	d, err := os.ReadFile(path)
	if err != nil || len(d) < 0x7c || (string(d[:4]) != "PSID" && string(d[:4]) != "RSID") {
		t.Fatalf("%s: not a SID file", path)
	}
	be := binary.BigEndian
	off, load, init, play := int(be.Uint16(d[6:])), be.Uint16(d[8:]), be.Uint16(d[10:]), be.Uint16(d[12:])
	start, speed := int(be.Uint16(d[16:])), be.Uint32(d[18:])
	body := d[off:]
	if load == 0 {
		load = binary.LittleEndian.Uint16(body)
		body = body[2:]
	}
	rec := &c64.RecordSID{}
	m := c64.New(c64.Config{SID: rec})
	c := m.CPU()
	copy(c.RAM[load:], body)
	if _, err := m.Call(init, byte(start-1), 5_000_000); err != nil {
		t.Fatalf("%s: init: %v", path, err)
	}
	if play != 0 {
		copy(c.RAM[tunePlayStub:], []byte{0x20, byte(play), byte(play >> 8), 0x4c, 0x31, 0xea})
		c.RAM[0x314], c.RAM[0x315] = tunePlayStub&0xff, tunePlayStub>>8
		if speed>>(uint(start-1)&31)&1 == 0 {
			period := m.FrameCycles() - 1
			m.Write(0xdc0e, 0x00)
			m.Write(0xdc04, byte(period))
			m.Write(0xdc05, byte(period>>8))
			m.Write(0xdc0e, 0x11)
		}
		c.P &^= mos6510.FlagI
	}
	begin := c.Cycles
	for c.Cycles < begin+cycles {
		c.Step()
	}
	l := &refLog{}
	for _, w := range rec.Writes {
		if w.Cycle >= begin && w.Cycle < begin+cycles && w.Reg < NumRegs {
			l.w(w.Cycle-begin, int(w.Reg), int(w.Val))
		}
	}
	// The recording starts after init: bring the chip to the state init left.
	var init0 []regEv
	for _, w := range rec.Writes {
		if w.Cycle < begin && w.Reg < NumRegs {
			init0 = append(init0, regEv{0, w.Reg, w.Val})
		}
	}
	l.ev = append(init0, l.ev...)
	return l
}

func tunePaths(t testing.TB) []string {
	var out []string
	files, _ := filepath.Glob("../../testdata/*.sid")
	out = append(out, files...)
	if dir := os.Getenv("BEATGLOW_SIDREF"); dir != "" {
		p := filepath.Join(dir, "..", "hvsc/C64Music/MUSICIANS/H/Hubbard_Rob/Commando.sid")
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// bandDiff prints and returns the RMS dB difference of 1/3 octave band
// levels (100 Hz to 14 kHz) over x[from:to].
func bandDiff(ref, our []float64, from, to int) (float64, string) {
	const n = 16384
	_, dr := bandLevels(welch(ref, from, to, n), n, clockPAL, 100, 14000, 3)
	_, do := bandLevels(welch(our, from, to, n), n, clockPAL, 100, 14000, 3)
	var e float64
	line := ""
	for i := range dr {
		d := do[i] - dr[i]
		line += fmt.Sprintf(" %+.1f", d)
		e += d * d
	}
	return math.Sqrt(e / float64(len(dr))), line
}

func TestTuneSpectra(t *testing.T) {
	refDir(t)
	secs := uint64(8)
	for _, path := range tunePaths(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".sid")
		l := tuneLog(t, path, secs*clockPAL)
		total := secs * clockPAL
		for _, m := range []Model{Model6581, Model8580} {
			ref := refRun(t, m, true, l, total)
			our := ourRun(m, NewAnalogMixer(m), l, total)
			from := 2 * clockPAL
			rms, line := bandDiff(ref, our, int(from), int(total))
			t.Logf("%s %v: band rms %.2f dB; time-domain error %.1f dB; bands:%s", name, m, rms, errDB(ref, our, int(from), int(total)), line)
		}
	}
}

// TestTuneNoFilter plays a tune with the filter routing removed, to tell
// errors of the filter from errors of the voices and the output stage.
func TestTuneNoFilter(t *testing.T) {
	refDir(t)
	secs := uint64(8)
	for _, path := range tunePaths(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".sid")
		l := tuneLog(t, path, secs*clockPAL)
		for i := range l.ev {
			if l.ev[i].reg == regResRoute {
				l.ev[i].val &^= 0x0f
			}
		}
		total := secs * clockPAL
		for _, m := range []Model{Model6581, Model8580} {
			ref := refRun(t, m, true, l, total)
			our := ourRun(m, NewAnalogMixer(m), l, total)
			rms, line := bandDiff(ref, our, int(2*clockPAL), int(total))
			t.Logf("%s %v unfiltered: band rms %.2f dB; bands:%s", name, m, rms, line)
		}
	}
}
