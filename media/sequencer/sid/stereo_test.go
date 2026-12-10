package sid_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer/sid"
)

const (
	stereoRate = 44100
	palClock   = 985248.0
)

// chipRegs are the SID frequency registers of the test tunes, one per chip.
var chipRegs = []uint16{0x1D45, 0x2E91, 0x492D}

// chipHz is the pitch of a frequency register on the PAL clock.
func chipHz(reg uint16) float64 { return float64(reg) * palClock / (1 << 24) }

// multiSID builds a PSID v4 tune of n chips. Each chip plays a full-level
// triangle at its own pitch from the init routine; the play routine does
// nothing. The chips sit at $D400, $D420 and $D440.
func multiSID(n int) []byte {
	const load = 0x1000
	var code []byte
	for i := range n {
		base := 0xD400 + 0x20*i
		poke := func(reg int, v byte) {
			a := uint16(base + reg)
			code = append(code, 0xA9, v, 0x8D, byte(a), byte(a>>8)) // LDA #v; STA a
		}
		poke(0x18, 0x0F) // Volume.
		poke(0x05, 0x00) // Attack and decay.
		poke(0x06, 0xF0) // Sustain at full level.
		poke(0x00, byte(chipRegs[i]))
		poke(0x01, byte(chipRegs[i]>>8))
		poke(0x04, 0x11) // Triangle, gate on.
	}
	code = append(code, 0x60) // RTS: init.
	play := load + len(code)
	code = append(code, 0x60) // RTS: play.

	h := make([]byte, 0x7C)
	copy(h, "PSID")
	binary.BigEndian.PutUint16(h[4:], 4)
	binary.BigEndian.PutUint16(h[6:], 0x7C)
	binary.BigEndian.PutUint16(h[0x0A:], load)
	binary.BigEndian.PutUint16(h[0x0C:], uint16(play))
	binary.BigEndian.PutUint16(h[0x0E:], 1)
	binary.BigEndian.PutUint16(h[0x10:], 1)
	copy(h[0x16:], "multi")
	h[0x7A] = 0x42 // Second SID at $D420.
	if n > 2 {
		h[0x7B] = 0x44 // Third SID at $D440.
	}
	h = append(h, load&0xFF, load>>8)
	return append(h, code...)
}

// renderLR reads frames from a source, both channels.
func renderLR(t testing.TB, src audio.Source[int32], frames int) (l, r []int32) {
	t.Helper()
	buf := audio.NewBuffer[int32](2, 4096)
	for len(l) < frames {
		n := min(frames-len(l), 4096)
		got, err := src.ReadFrames(audio.Buffer[int32]{buf[0][:n], buf[1][:n]})
		l = append(l, buf[0][:got]...)
		r = append(r, buf[1][:got]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return l, r
}

func equalPCM(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// toneEnergy returns the squared magnitude of the Hann-windowed component of
// x at hz.
func toneEnergy(x []int32, hz float64) float64 {
	var re, im float64
	n := float64(len(x))
	for i, v := range x {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/n)
		ph := 2 * math.Pi * hz * float64(i) / stereoRate
		re += w * float64(v) * math.Cos(ph)
		im += w * float64(v) * math.Sin(ph)
	}
	return (re*re + im*im) / (n * n)
}

func db(ratio float64) float64 { return 10 * math.Log10(ratio) }

// settled drops the first second of a render, where the tones start.
func settled(x []int32) []int32 { return x[stereoRate:] }

func tuneLR(t testing.TB, data []byte, opts ...sid.Option) (l, r []int32) {
	t.Helper()
	opts = append(opts, sid.WithDuration(time.Hour))
	l, r = renderLR(t, source(t, data, stereoRate, opts...), stereoRate*3)
	return settled(l), settled(r)
}

// A tune with one chip has identical channels at every width, and a tune
// with several chips has identical channels at width 0, the mono mix. The
// samples of that mono mix were checked bit for bit against the player
// before panning when panning was added; they depend on the SIMD path of the
// build, so the test does not pin them.
func TestMonoTunesAreUnchanged(t *testing.T) {
	for _, name := range tuneNames(t) {
		data := readTune(t, name)
		ref, _ := renderLR(t, source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(0)), stereoRate*2)
		for _, width := range []float64{0, 0.3, 1} {
			t.Run(fmt.Sprintf("%s/width%v", name, width), func(t *testing.T) {
				l, r := renderLR(t, source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(width)), stereoRate*2)
				if !equalPCM(l, r) {
					t.Fatal("channels of a mono tune differ")
				}
				if !equalPCM(l, ref) {
					t.Fatal("a mono tune depends on the stereo width")
				}
			})
		}
	}
}

func TestWidthZeroIsTheMonoMix(t *testing.T) {
	for _, n := range []int{2, 3} {
		l, r := renderLR(t, source(t, multiSID(n), stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(0)), stereoRate*2)
		if !equalPCM(l, r) {
			t.Fatalf("%d chips: channels differ at width 0", n)
		}
	}
}

func TestTwoSIDsPanHardLeftAndRight(t *testing.T) {
	data := multiSID(2)
	ml, _ := tuneLR(t, data, sid.WithStereo(0))
	l, r := tuneLR(t, data, sid.WithStereo(1))
	f0, f1 := chipHz(chipRegs[0]), chipHz(chipRegs[1])
	mono0, mono1 := toneEnergy(ml, f0), toneEnergy(ml, f1)
	// Each chip keeps its level on its own side and is absent from the other.
	if d := db(toneEnergy(l, f0) / mono0); math.Abs(d) > 0.1 {
		t.Errorf("chip 1 on the left is %.2f dB from the mono level", d)
	}
	if d := db(toneEnergy(r, f1) / mono1); math.Abs(d) > 0.1 {
		t.Errorf("chip 2 on the right is %.2f dB from the mono level", d)
	}
	if d := db(toneEnergy(r, f0) / mono0); d > -50 {
		t.Errorf("chip 1 leaks to the right at %.1f dB", d)
	}
	if d := db(toneEnergy(l, f1) / mono1); d > -50 {
		t.Errorf("chip 2 leaks to the left at %.1f dB", d)
	}
}

func TestThreeSIDsPanLeftCenterRight(t *testing.T) {
	data := multiSID(3)
	ml, _ := tuneLR(t, data, sid.WithStereo(0))
	l, r := tuneLR(t, data, sid.WithStereo(1))
	f := []float64{chipHz(chipRegs[0]), chipHz(chipRegs[1]), chipHz(chipRegs[2])}
	mono := []float64{toneEnergy(ml, f[0]), toneEnergy(ml, f[1]), toneEnergy(ml, f[2])}
	rel := func(x []int32, i int) float64 { return db(toneEnergy(x, f[i]) / mono[i]) }
	if d := rel(l, 0); math.Abs(d) > 0.1 {
		t.Errorf("chip 1 on the left: %.2f dB", d)
	}
	if d := rel(r, 0); d > -50 {
		t.Errorf("chip 1 on the right: %.1f dB", d)
	}
	// Equal power: the centered chip is 3 dB down on both sides.
	for name, x := range map[string][]int32{"left": l, "right": r} {
		if d := rel(x, 1); math.Abs(d+3.01) > 0.1 {
			t.Errorf("chip 2 on the %s: %.2f dB, want -3.01", name, d)
		}
	}
	if d := rel(l, 2); d > -50 {
		t.Errorf("chip 3 on the left: %.1f dB", d)
	}
	if d := rel(r, 2); math.Abs(d) > 0.1 {
		t.Errorf("chip 3 on the right: %.2f dB", d)
	}
}

func TestWidthNarrowsTheSeparation(t *testing.T) {
	data := multiSID(2)
	f0 := chipHz(chipRegs[0])
	prev := math.Inf(1)
	for _, w := range []float64{1, 0.75, 0.5, 0.25, 0} {
		l, r := tuneLR(t, data, sid.WithStereo(w))
		// The pan angle of chip 1 is (1-w)*pi/4 from hard left, and its
		// left to right power ratio is that of cos to sin.
		theta := (1 - w) * math.Pi / 4
		want := db(math.Pow(math.Cos(theta)/math.Sin(theta), 2))
		if w == 1 {
			want = math.Inf(1)
		}
		got := db(toneEnergy(l, f0) / toneEnergy(r, f0))
		if w == 0 {
			want = 0
		}
		if w > 0 && w < 1 && math.Abs(got-want) > 0.2 {
			t.Errorf("width %v: left to right %.2f dB, want %.2f", w, got, want)
		}
		if got >= prev {
			t.Errorf("width %v: separation %.1f dB did not shrink from %.1f", w, got, prev)
		}
		prev = got
		// No channel peaks above the mono mix.
		ml, mr := tuneLR(t, data, sid.WithStereo(0))
		if pk, mpk := peak(l, r), peak(ml, mr); pk > mpk {
			t.Errorf("width %v: peak %d above the mono peak %d", w, pk, mpk)
		}
	}
}

func peak(l, r []int32) int32 {
	var p int32
	for i := range l {
		p = max(p, l[i], -l[i], r[i], -r[i])
	}
	return p
}

func TestStereoWidthIsValidated(t *testing.T) {
	for _, w := range []float64{-0.1, 1.1, math.NaN(), math.Inf(1)} {
		if _, err := sid.Load(bytes.NewReader(multiSID(2)), sid.WithStereo(w)); !errors.Is(err, sid.ErrStereoWidth) {
			t.Errorf("width %v: error %v, want ErrStereoWidth", w, err)
		}
	}
}

// Seeking in a stereo tune lands on the samples of a play-through.
func TestStereoSeekMatchesPlayThrough(t *testing.T) {
	data := multiSID(3)
	const from = stereoRate * 3
	refL, refR := renderLR(t, source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(1)), from+2000)
	src := source(t, data, stereoRate, sid.WithDuration(time.Hour), sid.WithStereo(1))
	if err := src.(audio.FrameSeeker).SeekFrame(from); err != nil {
		t.Fatal(err)
	}
	l, r := renderLR(t, src, 2000)
	for _, c := range []struct{ got, want []int32 }{{l, refL[from:]}, {r, refR[from:]}} {
		var worst int32
		for i := range c.got {
			worst = max(worst, c.got[i]-c.want[i], c.want[i]-c.got[i])
		}
		if worst > 3 {
			t.Fatalf("seek differs from play-through by %d", worst)
		}
	}
	// Seeking back restarts both channels.
	if err := src.(audio.FrameSeeker).SeekFrame(stereoRate); err != nil {
		t.Fatal(err)
	}
	l, r = renderLR(t, src, 2000)
	if equalPCM(l, r) {
		t.Fatal("channels equal after a seek back")
	}
}

// TestHVSCMultiSIDEnergySplit spot-checks real tunes with two and three
// SIDs of the HVSC tree that BEATGLOW_HVSC_DIR names.
func TestHVSCMultiSIDEnergySplit(t *testing.T) {
	root := hvsctest.Dir(t)
	found := map[int]int{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".sid" || found[2] >= 4 && found[3] >= 4 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) < 0x7C || binary.BigEndian.Uint16(data[4:]) < 3 {
			return nil
		}
		n := 1
		if data[0x7A] != 0 {
			n = 2
			if binary.BigEndian.Uint16(data[4:]) >= 4 && data[0x7B] != 0 {
				n = 3
			}
		}
		if n < 2 || found[n] >= 4 {
			return nil
		}
		m, err := sid.Load(bytes.NewReader(data), sid.WithDuration(time.Hour))
		if err != nil {
			return nil
		}
		src, err := m.NewSource(context.Background(), stereoRate)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		found[n]++
		l, r := renderLR(t, src, stereoRate*20)
		el, er := rms(l), rms(r)
		t.Logf("%dSID %s: rms L %.0f R %.0f, L/R %+.2f dB, peak %d", n, path[len(root):], el, er, db(el*el/(er*er)), peak(l, r))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found[2] == 0 || found[3] == 0 {
		t.Fatalf("found %v tunes", found)
	}
}
