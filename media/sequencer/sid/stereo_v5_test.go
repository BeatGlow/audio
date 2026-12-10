package sid_test

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/sid"
)

// v5Hz are the pitches of up to six chips of a version 5 test tune, far
// enough apart that each tone is measured on its own.
var v5Hz = []float64{330, 440, 587, 784, 1047, 1397}

// multiSIDv5 builds a PSID v5 tune of n chips at $D400, $D420, $D440 and so on
// (address configuration 0). Each chip plays a full-level triangle at its own
// pitch from the init routine. layout and mode fill flags bits 6-9.
func multiSIDv5(n int, layout, mode uint16) []byte {
	const load = 0x1000
	var code []byte
	for i := range n {
		base := 0xD400 + 0x20*i
		reg := uint16(v5Hz[i] * (1 << 24) / palClock)
		poke := func(r int, v byte) {
			a := uint16(base + r)
			code = append(code, 0xA9, v, 0x8D, byte(a), byte(a>>8)) // LDA #v; STA a
		}
		poke(0x18, 0x0F)
		poke(0x05, 0x00)
		poke(0x06, 0xF0)
		poke(0x00, byte(reg))
		poke(0x01, byte(reg>>8))
		poke(0x04, 0x11) // Triangle, gate on.
	}
	code = append(code, 0x60)
	play := load + len(code)
	code = append(code, 0x60)

	h := make([]byte, 0x7C)
	copy(h, "PSID")
	binary.BigEndian.PutUint16(h[4:], 5)
	binary.BigEndian.PutUint16(h[6:], 0x7C)
	binary.BigEndian.PutUint16(h[0x0A:], load)
	binary.BigEndian.PutUint16(h[0x0C:], uint16(play))
	binary.BigEndian.PutUint16(h[0x0E:], 1)
	binary.BigEndian.PutUint16(h[0x10:], 1)
	copy(h[0x16:], "multi\x00test\x00v5")
	binary.BigEndian.PutUint16(h[0x76:], layout<<6|mode<<8)
	if n > 1 {
		h[0x7A] = byte(n) // Configuration 0: step $20.
	}
	h = append(h, load&0xFF, load>>8)
	return append(h, code...)
}

// TestV5PanningPlacesEveryChip renders a tune per layout and mode and checks
// each chip's tone on both channels against the mono mix: a chip on one side
// keeps its level there and vanishes from the other, a centered chip is
// 3 dB down on both.
func TestV5PanningPlacesEveryChip(t *testing.T) {
	tests := []struct {
		name         string
		chips        int
		layout, mode uint16
		want         string // Position of each chip: L, C or R.
	}{
		{"standard direct, 2", 2, 0, 0, "LR"},
		{"standard direct, 3", 3, 0, 0, "LRL"},
		{"lcr direct, 3", 3, 1, 0, "LCR"},
		{"lcr direct, 4", 4, 1, 0, "LCRL"},
		{"center first direct, 3", 3, 2, 0, "CLR"},
		{"center first direct, 4", 4, 2, 0, "CCLR"},
		{"standard reverse, 3", 3, 0, 1, "RLR"},
		{"lcr reverse, 3", 3, 1, 1, "RCL"},
		{"center first reverse, 4", 4, 2, 1, "RLCC"},
		{"standard group, 4", 4, 0, 2, "LLRR"},
		{"lcr group, 5", 5, 1, 2, "LLCRR"},
		{"center first group, 6", 6, 2, 2, "CCLLRR"},
		{"standard spread, 5", 5, 0, 3, "LLLRR"},
		{"lcr spread, 4", 4, 1, 3, "LCCR"},
		{"center first spread, 5", 5, 2, 3, "CCCLR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := multiSIDv5(tc.chips, tc.layout, tc.mode)
			ml, _ := tuneLR(t, data, sid.WithStereo(0))
			l, r := tuneLR(t, data, sid.WithStereo(1))
			for i, pos := range tc.want {
				mono := toneEnergy(ml, v5Hz[i])
				gl := db(toneEnergy(l, v5Hz[i]) / mono)
				gr := db(toneEnergy(r, v5Hz[i]) / mono)
				var wl, wr float64
				switch pos {
				case 'L':
					wl, wr = 0, -60
				case 'R':
					wl, wr = -60, 0
				default:
					wl, wr = -3.01, -3.01
				}
				// -60 stands for "absent": anything below -45 dB passes.
				ok := func(got, want float64) bool {
					if want == -60 {
						return got < -45
					}
					return math.Abs(got-want) < 0.1
				}
				if !ok(gl, wl) || !ok(gr, wr) {
					t.Errorf("chip %d (%c): left %.2f dB, right %.2f dB of the mono level; want %c", i+1, pos, gl, gr, pos)
				}
			}
		})
	}
}

// A tune with every chip centered is the mono mix, whatever the width.
func TestV5CenteredTunesAreTheMonoMix(t *testing.T) {
	for _, tc := range []struct {
		name         string
		chips        int
		layout, mode uint16
	}{
		{"fully centered", 3, 3, 0},
		{"center first with two chips", 2, 2, 0},
		{"lcr spread with two chips", 2, 1, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := multiSIDv5(tc.chips, tc.layout, tc.mode)
			ml, mr := renderLR(t, source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(0)), stereoRate*2)
			for _, w := range []float64{0.5, 1} {
				l, r := renderLR(t, source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(w)), stereoRate*2)
				if !equalPCM(l, r) || !equalPCM(l, ml) || !equalPCM(r, mr) {
					t.Errorf("width %v: differs from the mono mix", w)
				}
			}
		})
	}
}

// Width 0 mixes every chip to both channels, as for a version 4 tune with the
// same chips.
func TestV5WidthZeroMatchesV4(t *testing.T) {
	for _, n := range []int{2, 3} {
		v4 := multiSID(n)
		l4, r4 := renderLR(t, source(t, v4, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(0)), stereoRate*2)
		// Same chip pitches: patch the v5 tune's registers by rebuilding it from v4's code.
		v5 := append([]byte(nil), v4...)
		binary.BigEndian.PutUint16(v5[4:], 5)
		v5[0x7A], v5[0x7B] = byte(n), 0
		binary.BigEndian.PutUint16(v5[0x76:], 1<<6) // L/C/R.
		l5, r5 := renderLR(t, source(t, v5, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(0)), stereoRate*2)
		if !equalPCM(l4, l5) || !equalPCM(r4, r5) || !equalPCM(l5, r5) {
			t.Errorf("%d chips: v5 at width 0 differs from v4", n)
		}
	}
}

// A narrower width pulls a panned chip toward the center and leaves a
// centered chip where it is.
func TestV5WidthScalesTheLayout(t *testing.T) {
	data := multiSIDv5(3, 1, 0) // L/C/R.
	ml, _ := tuneLR(t, data, sid.WithStereo(0))
	l, r := tuneLR(t, data, sid.WithStereo(0.5))
	centerL := db(toneEnergy(l, v5Hz[1]) / toneEnergy(ml, v5Hz[1]))
	centerR := db(toneEnergy(r, v5Hz[1]) / toneEnergy(ml, v5Hz[1]))
	if math.Abs(centerL-centerR) > 0.05 {
		t.Errorf("centered chip: left %.2f dB, right %.2f dB at width 0.5", centerL, centerR)
	}
	leak := db(toneEnergy(r, v5Hz[0]) / toneEnergy(ml, v5Hz[0]))
	if leak < -30 || leak > -3 {
		t.Errorf("left chip leaks %.2f dB into the right channel at width 0.5, want between -30 and -3", leak)
	}
}

// TestV5EmbeddedSongLengthSetsTheLength checks the length order for a version 5
// file with a song length table: the table of the file counts when no
// database is given or the database has no entry, an entry of a database
// passed to WithSongLengths wins over it, and WithDuration wins over both.
func TestV5EmbeddedSongLengthSetsTheLength(t *testing.T) {
	data := multiSIDv5(1, 0, 0)
	flags := binary.BigEndian.Uint16(data[0x76:])
	binary.BigEndian.PutUint16(data[0x76:], flags|1<<10)
	data = append(data, 0x01, 0x23, 0x04, 0x56) // 1:23.456 in BCD.
	const embedded = time.Minute + 23*time.Second + 456*time.Millisecond

	m, err := sid.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := moduleLength(t, m); got != embedded {
		t.Fatalf("without a database: length %v, want %v", got, embedded)
	}
	if m, err = sid.Load(bytes.NewReader(data), sid.WithSongLengths(nil)); err != nil {
		t.Fatal(err)
	}
	if got := moduleLength(t, m); got != embedded {
		t.Fatalf("with the database lookup off: length %v, want %v", got, embedded)
	}
	sum := md5.Sum(data)
	db, err := sid.ParseSongLengths(strings.NewReader("[Database]\n" + hex.EncodeToString(sum[:]) + "=0:07.000\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m, err = sid.Load(bytes.NewReader(data), sid.WithSongLengths(db)); err != nil {
		t.Fatal(err)
	}
	if got := moduleLength(t, m); got != 7*time.Second {
		t.Fatalf("with a database entry: length %v, want 7s", got)
	}
	if m, err = sid.Load(bytes.NewReader(data), sid.WithSongLengths(db), sid.WithDuration(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := moduleLength(t, m); got != 3*time.Second {
		t.Fatalf("with WithDuration: length %v, want 3s", got)
	}
}

// moduleLength returns the length a fresh source of m reports at 48 kHz.
func moduleLength(t *testing.T, m *sid.Module) time.Duration {
	t.Helper()
	src, err := m.NewSource(t.Context(), 48000)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := src.(interface{ FrameCount() (int64, bool) }).FrameCount()
	if !ok {
		t.Fatal("length unknown")
	}
	return time.Duration(n) * time.Second / 48000
}

// TestV5OpensThroughTheMediaReader checks that a version 5 tune is recognized
// by format detection, so ba and other media readers can play it.
func TestV5OpensThroughTheMediaReader(t *testing.T) {
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(multiSIDv5(4, 0, 0)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if got := r.PCMFormat().Layout; len(got) != 2 {
		t.Fatalf("layout %v", got)
	}
}
