package c64

import (
	"encoding/binary"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/mos6510"
)

const tuneGlob = "../../testdata/*.sid"

// tune is a parsed PSID file.
type tune struct {
	name             string
	load, init, play uint16
	start            int
	speed            uint32
	body             []byte
}

func loadTunes(tb testing.TB) []tune {
	files, err := filepath.Glob(tuneGlob)
	if err != nil || len(files) == 0 {
		tb.Skip("no PSID files")
	}
	var out []tune
	for _, f := range files {
		d, err := os.ReadFile(f)
		if err != nil || len(d) < 0x7c || string(d[:4]) != "PSID" {
			tb.Fatalf("%s: not a PSID file", f)
		}
		be := binary.BigEndian.Uint16
		tn := tune{
			name: strings.TrimSuffix(filepath.Base(f), ".sid"),
			load: be(d[8:]), init: be(d[10:]), play: be(d[12:]), start: int(be(d[16:])),
			speed: binary.BigEndian.Uint32(d[18:]),
			body:  d[be(d[6:]):],
		}
		if tn.load == 0 {
			tn.load = binary.LittleEndian.Uint16(tn.body)
			tn.body = tn.body[2:]
		}
		if tn.play == 0 {
			tb.Fatalf("%s: no play address", f)
		}
		out = append(out, tn)
	}
	return out
}

// countSID counts writes per frame and hashes every access. It does not
// allocate when frames is preallocated or nil.
type countSID struct {
	frameCycles uint64
	frames      []int
	total       uint64
	hash        uint64
}

func (s *countSID) Read(byte, uint64) byte { return 0 }

func (s *countSID) Write(reg, v byte, cycle uint64) {
	s.total++
	s.hash = (s.hash ^ (cycle<<16 | uint64(reg)<<8 | uint64(v))) * 1099511628211
	if f := int(cycle / s.frameCycles); f < len(s.frames) {
		s.frames[f]++
	}
}

const (
	playStub  = 0x0340
	ioLoop    = 0x0358
	stubEnd   = 0x0368
	tenSecond = 10 * ClockPAL
)

// Playback modes. Each drives play once per interrupt.
const (
	modeCIA    = "cia"    // CIA1 timer IRQ, idle loop "JMP *"
	modeIO     = "io"     // modeCIA with a main loop that polls I/O
	modeRaster = "raster" // VIC raster IRQ, bad lines and sprite DMA
	modeNMI    = "nmi"    // CIA2 timer NMI
)

var modes = []string{modeCIA, modeIO, modeRaster, modeNMI}

// setupMode loads a tune, runs init and starts the play interrupt for a mode.
//
//   - cia: play runs from a CIA1 timer IRQ through $FFFE, $FF48, ($0314) and
//     a RAM stub "JSR play; JMP $EA31". Speed flag 0 (vertical blank) uses a
//     CIA1 timer of one PAL frame, 50 Hz. Speed flag 1 keeps the CIA default
//     of the reset routine (about 60 Hz), unless the init routine
//     reprogrammed the timer. The main loop is the "JMP *" of the Call trap.
//   - io: as cia, with the main loop at ioLoop reading the raster line, CIA1
//     timer A and CIA2 timer B, writing the border colour, then "JMP loop".
//   - raster: CIA1 IRQs masked, a raster IRQ at line $40 with the display on
//     (YSCROLL 3, so bad lines steal cycles) and all eight sprites enabled,
//     four of them Y expanded. The handler acknowledges the VIC and calls
//     play.
//   - nmi: CIA1 IRQs masked, CIA2 timer A at one PAL frame drives NMI
//     through $FFFA, $FE43, ($0318) and a stub that acknowledges CIA2.
func setupMode(tb testing.TB, tn tune, sid SID, mode string) *Machine {
	m := New(Config{SID: sid})
	c := m.CPU()
	if int(tn.load)+len(tn.body) > 0x10000 || tn.load < stubEnd && int(tn.load)+len(tn.body) > playStub {
		tb.Fatalf("%s overlaps the play stub", tn.name)
	}
	copy(c.RAM[tn.load:], tn.body)
	if _, err := m.Call(tn.init, byte(tn.start-1), 2_000_000); err != nil {
		tb.Fatalf("%s: init: %v", tn.name, err)
	}
	pl, ph := byte(tn.play), byte(tn.play>>8)
	period := m.FrameCycles() - 1
	switch mode {
	case modeCIA, modeIO:
		copy(c.RAM[playStub:], []byte{0x20, pl, ph, 0x4c, 0x31, 0xea})
		c.RAM[0x314], c.RAM[0x315] = playStub&0xff, playStub>>8
		if tn.speed>>(uint(tn.start-1)&31)&1 == 0 {
			m.Write(0xdc0e, 0x00)
			m.Write(0xdc04, byte(period))
			m.Write(0xdc05, byte(period>>8))
			m.Write(0xdc0e, 0x11)
		}
		if mode == modeIO {
			copy(c.RAM[ioLoop:], []byte{
				0xad, 0x12, 0xd0, // LDA $D012
				0x8d, 0x20, 0xd0, // STA $D020
				0xad, 0x04, 0xdc, // LDA $DC04
				0xad, 0x06, 0xdd, // LDA $DD06
				0x4c, ioLoop & 0xff, ioLoop >> 8,
			})
			c.PC = ioLoop
		}
	case modeRaster:
		// LDA #$0F; STA $D019; JSR play; JMP $EA81
		copy(c.RAM[playStub:], []byte{0xa9, 0x0f, 0x8d, 0x19, 0xd0, 0x20, pl, ph, 0x4c, 0x81, 0xea})
		c.RAM[0x314], c.RAM[0x315] = playStub&0xff, playStub>>8
		m.Write(0xdc0d, 0x7f)
		for k := uint16(0); k < 8; k++ {
			m.Write(0xd001+2*k, byte(0x38+24*k))
		}
		m.Write(0xd017, 0xaa)
		m.Write(0xd015, 0xff)
		m.Write(0xd012, 0x40)
		m.Write(0xd011, 0x1b)
		m.Write(0xd019, 0x0f)
		m.Write(0xd01a, 0x01)
	case modeNMI:
		// PHA; TXA; PHA; TYA; PHA; LDA $DD0D; JSR play; JMP $FEBC
		copy(c.RAM[playStub:], []byte{0x48, 0x8a, 0x48, 0x98, 0x48, 0xad, 0x0d, 0xdd, 0x20, pl, ph, 0x4c, 0xbc, 0xfe})
		c.RAM[0x318], c.RAM[0x319] = playStub&0xff, playStub>>8
		m.Write(0xdc0d, 0x7f)
		m.Write(0xdd0e, 0x00)
		m.Write(0xdd04, byte(period))
		m.Write(0xdd05, byte(period>>8))
		m.Write(0xdd0d, 0x81)
		m.Write(0xdd0e, 0x11)
	default:
		tb.Fatalf("unknown mode %q", mode)
	}
	c.P &^= mos6510.FlagI
	return m
}

type result struct {
	frames []int
	hash   uint64
	total  uint64
	cycles uint64
	ramSum uint64
	calls  int
	trace  uint64
}

// golden returns the values that must not change.
func (r result) golden() string {
	return fmt.Sprintf("sid=%016x writes=%d cycles=%d ram=%016x calls=%d trace=%016x",
		r.hash, r.total, r.cycles, r.ramSum, r.calls, r.trace)
}

// playTune plays ten seconds. The trace hash covers the cycle and the
// registers at every instruction boundary, so any shift of a bus access, a
// stall or an interrupt changes it.
func playTune(tb testing.TB, tn tune, mode string) result {
	s := &countSID{frameCycles: 63 * 312}
	m := setupMode(tb, tn, s, mode)
	c := m.CPU()
	start := c.Cycles
	s.frames = make([]int, (start+tenSecond)/s.frameCycles+2)
	calls := 0
	var trace uint64 = 14695981039346656037
	for c.Cycles < start+tenSecond {
		if c.PC == tn.play {
			calls++
		}
		c.Step()
		trace = (trace ^ c.Cycles) * 1099511628211
		trace = (trace ^ (uint64(c.PC)<<40 | uint64(c.A)<<32 | uint64(c.X)<<24 | uint64(c.Y)<<16 | uint64(c.S)<<8 | uint64(c.P))) * 1099511628211
	}
	h := fnv.New64a()
	h.Write(c.RAM[:])
	return result{s.frames, s.hash, s.total, c.Cycles, h.Sum64(), calls, trace}
}

// runTune plays ten seconds through Machine.Run, in chunks of uneven length,
// so that runs end at any point of the idle loop and the handlers.
func runTune(tb testing.TB, tn tune, mode string) result {
	s := &countSID{frameCycles: 63 * 312}
	m := setupMode(tb, tn, s, mode)
	c := m.CPU()
	end := c.Cycles + tenSecond
	for chunk := uint64(1); c.Cycles < end; chunk = chunk*7%100003 + 1 {
		m.Run(min(c.Cycles+chunk, end))
	}
	h := fnv.New64a()
	h.Write(c.RAM[:])
	return result{hash: s.hash, total: s.total, cycles: c.Cycles, ramSum: h.Sum64()}
}

// goldenPlay holds the results of the machine before its optimization. Run
// with -golden to print them.
var goldenPlay = map[string]string{
	"Advanced/cia":                      "sid=9e5e1760a6cfcd15 writes=13477 cycles=9853455 ram=aeab906ef8351ca3 calls=501 trace=0cd48be696931cd3",
	"Advanced/io":                       "sid=6bd5e0dbd762cd15 writes=13477 cycles=9853458 ram=4abde9e677d458c4 calls=501 trace=589d8253bad4c2fa",
	"Advanced/raster":                   "sid=78ba02fe3bdf354f writes=13504 cycles=9853456 ram=162124d961ccf2b2 calls=502 trace=82cb9504f4843f85",
	"Advanced/nmi":                      "sid=c61f908f19d9cd15 writes=13477 cycles=9853455 ram=1ab4bcf14586899b calls=501 trace=1757a7ef2abfa45d",
	"Brubaker_intro/cia":                "sid=f091232c2b45bfee writes=20515 cycles=9854041 ram=d3c11856953e4814 calls=1001 trace=eca9775e7beb8412",
	"Brubaker_intro/io":                 "sid=163ccf723fdebfee writes=20515 cycles=9854040 ram=b00b36f74e2a9258 calls=1001 trace=b170b9eb0a76ef10",
	"Brubaker_intro/raster":             "sid=7bee5cec35fc8b86 writes=10295 cycles=9854040 ram=db2c3e20859de581 calls=502 trace=948ba679db4327d1",
	"Brubaker_intro/nmi":                "sid=7195da7fc4de75fa writes=10277 cycles=9854041 ram=42c623aae974795e calls=501 trace=e9fb0618b2a5cbbe",
	"Guldkornekspressen_Jingles/cia":    "sid=e8ae0630476a4a9e writes=2894 cycles=9853456 ram=2194798e33629de8 calls=501 trace=931cb409d4d6654b",
	"Guldkornekspressen_Jingles/io":     "sid=c37ed19eeff34a9e writes=2894 cycles=9853457 ram=faf14cc2e9d8f6c7 calls=501 trace=8ed05de5cb8fce57",
	"Guldkornekspressen_Jingles/raster": "sid=2c572eac3dd44a9e writes=2894 cycles=9853455 ram=66dd1128263fb059 calls=502 trace=dc0185ef6a5e6e7d",
	"Guldkornekspressen_Jingles/nmi":    "sid=28f2d1bfae614a9e writes=2894 cycles=9853456 ram=c2f37469fddda6d8 calls=501 trace=c6dfaa0ed201f1ba",
	"Maduplec3/cia":                     "sid=c45bdfabcf97a569 writes=30239 cycles=9853975 ram=dc7bc89f2bab6cfe calls=1502 trace=47f60a70b699a1bb",
	"Maduplec3/io":                      "sid=c8255bc942e5a569 writes=30239 cycles=9853977 ram=c04328aa9e859f32 calls=1502 trace=40b974a7b4549adc",
	"Maduplec3/raster":                  "sid=d0adef52a31bdfc7 writes=10153 cycles=9853976 ram=232641668441c7d7 calls=502 trace=188ecf0a8d453cd0",
	"Maduplec3/nmi":                     "sid=86d859ba13b231af writes=10135 cycles=9853975 ram=3cda12a1e020b5dd calls=501 trace=2c32b87f54f33a89",
	"Ninjackie/cia":                     "sid=2ec7c960ab48dc49 writes=10345 cycles=9854026 ram=60aeddae6a32babb calls=501 trace=b3e4caf7eba4e7b9",
	"Ninjackie/io":                      "sid=d4bd0307122ddc49 writes=10345 cycles=9854028 ram=0e006474abf13568 calls=501 trace=141458253d859129",
	"Ninjackie/raster":                  "sid=223d29a99e58c7d9 writes=10369 cycles=9854027 ram=11c0ab8634515683 calls=502 trace=db5ceae9cc6cf03a",
	"Ninjackie/nmi":                     "sid=5ada5623d95edc49 writes=10345 cycles=9854026 ram=ec50dced8034546f calls=501 trace=a4f0a7ca0738b5fa",
	"Supernova/cia":                     "sid=364882b82c2ac81d writes=13384 cycles=9853543 ram=07f2fccb545a6fc5 calls=501 trace=fdac297422d4cfca",
	"Supernova/io":                      "sid=af43559a5198c81d writes=13384 cycles=9853543 ram=2221c3b2fb9697d2 calls=501 trace=42a08c3328ce9abc",
	"Supernova/raster":                  "sid=d7279e13e56ca5b9 writes=13411 cycles=9853542 ram=d4348e92516e0fa8 calls=502 trace=b3b17d5ab075b89b",
	"Supernova/nmi":                     "sid=6f5eb14ed9f1c81d writes=13384 cycles=9853543 ram=f37c03d92d8588d5 calls=501 trace=25c255aa2924b9fe",
}

var printGolden = flag.Bool("golden", false, "print the golden playback results")

func TestPlayTunes(t *testing.T) {
	for _, tn := range loadTunes(t) {
		t.Run(tn.name, func(t *testing.T) {
			r1 := playTune(t, tn, modeCIA)
			r2 := playTune(t, tn, modeCIA)
			if r1.total == 0 {
				t.Fatal("no SID writes")
			}
			// Play runs at least at 50 Hz. Some tunes (the jingle collection)
			// go silent when a jingle ends, so writes are required in every
			// frame of the first two seconds only.
			if r1.calls < 495 {
				t.Errorf("play called %d times in 10 s, want at least 495", r1.calls)
			}
			first := -1
			for i := 0; i < 100; i++ {
				if r1.frames[i] != 0 && first < 0 {
					first = i
				}
				if first >= 0 && r1.frames[i] == 0 {
					t.Errorf("frame %d has no SID write (writes began in frame %d)", i, first)
					break
				}
			}
			if first < 0 || first > 2 {
				t.Errorf("first SID write in frame %d", first)
			}
			if r1.golden() != r2.golden() {
				t.Errorf("runs differ: %s vs %s", r1.golden(), r2.golden())
			}
		})
	}
}

// TestPlayGolden checks every playback mode against the recorded results.
// Guard only; the spec tests are in machine_test.go and driver_test.go.
func TestPlayGolden(t *testing.T) {
	for _, tn := range loadTunes(t) {
		for _, mode := range modes {
			key := tn.name + "/" + mode
			t.Run(key, func(t *testing.T) {
				r := playTune(t, tn, mode)
				if r.calls < 450 {
					t.Errorf("play called %d times in 10 s", r.calls)
				}
				got := r.golden()
				if *printGolden {
					fmt.Printf("\t%q: %q,\n", key, got)
					return
				}
				if want := goldenPlay[key]; got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
				// Run must end in the same state as stepping.
				q := runTune(t, tn, mode)
				if q.hash != r.hash || q.total != r.total || q.cycles != r.cycles || q.ramSum != r.ramSum {
					t.Errorf("Run differs from Step: sid=%016x writes=%d cycles=%d ram=%016x",
						q.hash, q.total, q.cycles, q.ramSum)
				}
			})
		}
	}
}

func BenchmarkMachinePlay(b *testing.B) {
	for _, tn := range loadTunes(b) {
		b.Run(tn.name, func(b *testing.B) { benchPlay(b, tn, modeCIA) })
	}
}

// BenchmarkMachineMode plays the tunes in the other modes: I/O polling, VIC
// raster IRQs with bad lines and sprites, and CIA2 NMIs.
func BenchmarkMachineMode(b *testing.B) {
	tunes := loadTunes(b)
	for _, mode := range modes[1:] {
		for _, tn := range tunes {
			b.Run(mode+"/"+tn.name, func(b *testing.B) { benchPlay(b, tn, mode) })
		}
	}
}

func benchPlay(b *testing.B, tn tune, mode string) {
	s := &countSID{frameCycles: 63 * 312}
	m := setupMode(b, tn, s, mode)
	c := m.CPU()
	b.ReportAllocs()
	b.ResetTimer()
	start := c.Cycles
	for i := 0; i < b.N; i++ {
		m.Run(c.Cycles + tenSecond)
	}
	b.StopTimer()
	b.ReportMetric(float64(c.Cycles-start)/b.Elapsed().Seconds(), "cycles/s")
}
