package sid

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The tests in this file compare the chip with the reference harness
// (BEATGLOW_SIDREF is the harness directory) and skip without it. They do
// not commit or depend on any reference data.

type refEvent struct {
	cycle uint64
	write bool
	reg   byte
	val   byte
}

// refReads runs events through the harness sidregs and returns the values
// of the reads in order.
func refReads(t testing.TB, m Model, evs []refEvent) []byte {
	t.Helper()
	dir := os.Getenv("BEATGLOW_SIDREF")
	if dir == "" {
		t.Skip("BEATGLOW_SIDREF not set")
	}
	tmp := t.TempDir()
	logf := filepath.Join(tmp, "log.txt")
	var sb strings.Builder
	for _, e := range evs {
		if e.write {
			fmt.Fprintf(&sb, "%d W %d %d\n", e.cycle, e.reg, e.val)
		} else {
			fmt.Fprintf(&sb, "%d R %d\n", e.cycle, e.reg)
		}
	}
	if err := os.WriteFile(logf, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "reads.txt")
	cmd := exec.Command(filepath.Join(dir, "sidregs"), "-m", m.String(), logf, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sidregs: %v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var vals []byte
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		v, err := strconv.ParseUint(fs[3], 0, 8)
		if err != nil {
			t.Fatal(err)
		}
		vals = append(vals, byte(v))
	}
	return vals
}

// chipReads replays events on a chip the way refReads does.
func chipReads(c *Chip, evs []refEvent) []byte {
	var vals []byte
	for _, e := range evs {
		if e.write {
			c.Write(e.reg, e.val, e.cycle)
		} else {
			vals = append(vals, c.Read(e.reg, e.cycle))
		}
	}
	return vals
}

// sweepEvents sets up voice 3 with the given control bits and frequency,
// clears test at cycle 500 and reads OSC3 every cycle for n cycles. With
// ring set, voice 2 runs at $8000 until the cycle ringStop and then stops.
func sweepEvents(sel byte, ring bool, freq, pw uint16, n int, ringStop uint64) []refEvent {
	var evs []refEvent
	w := func(c uint64, reg, v byte) { evs = append(evs, refEvent{c, true, reg, v}) }
	ctrl := sel << 4
	if ring {
		ctrl |= ctrlRing
		w(1, 7, 0)
		w(1, 8, 0x80)
		w(1, 11, ctrlTest)
		w(3, 11, 0x20)
		w(ringStop, 7, 0)
		w(ringStop, 8, 0)
	}
	w(4, 14, byte(freq))
	w(4, 15, byte(freq>>8))
	w(4, 16, byte(pw))
	w(4, 17, byte(pw>>8))
	w(4, 18, ctrl|ctrlTest)
	w(500, 18, ctrl)
	for i := 0; i < n; i++ {
		evs = append(evs, refEvent{uint64(500 + i), false, regOsc3, 0})
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].cycle < evs[j].cycle })
	return evs
}

type combStat struct {
	n, exact, maxAbs int
	sumAbs           float64
}

func (s *combStat) add(got, want byte) {
	s.n++
	d := int(got) - int(want)
	if d < 0 {
		d = -d
	}
	if d == 0 {
		s.exact++
	}
	s.sumAbs += float64(d)
	s.maxAbs = max(s.maxAbs, d)
}

func (s *combStat) String() string {
	return fmt.Sprintf("reads %d exact %.4f max %d mean %.3f", s.n, float64(s.exact)/float64(s.n), s.maxAbs, s.sumAbs/float64(s.n))
}

// TestCombinedAgainstReference reports the error of the fitted combiner
// against the reference harness over full OSC3 sweeps.
func TestCombinedAgainstReference(t *testing.T) {
	type sc struct {
		sel  byte
		ring bool
		freq uint16
		pw   uint16
	}
	for _, m := range []Model{Model6581, Model8580} {
		var tot combStat
		for _, s := range []sc{
			{SelTriangle | SelSawtooth, false, 4096, 0},
			{SelTriangle | SelPulse, false, 4096, 0},
			{SelTriangle | SelPulse, true, 4096, 0},
			{SelSawtooth | SelPulse, false, 4096, 0},
			{SelTriangle | SelSawtooth | SelPulse, false, 4096, 0},
			{SelTriangle | SelPulse, false, 4096, 0x800},
			{SelSawtooth | SelPulse, false, 4096, 0x400},
			{SelTriangle | SelSawtooth | SelPulse, false, 0x1234, 0xc00},
			{SelTriangle | SelSawtooth, false, 0x0777, 0},
			{SelSawtooth | SelPulse, false, 0x2e5, 0x300},
		} {
			want := refReads(t, m, sweepEvents(s.sel, s.ring, s.freq, s.pw, 9000, 258))
			got := chipReads(New(m), sweepEvents(s.sel, s.ring, s.freq, s.pw, 9000, 258))
			var st combStat
			for i := range want {
				st.add(got[i], want[i])
			}
			tot.n += st.n
			tot.exact += st.exact
			tot.sumAbs += st.sumAbs
			tot.maxAbs = max(tot.maxAbs, st.maxAbs)
			t.Logf("%v sel %d ring %v freq %#x pw %#x: %v", m, s.sel, s.ring, s.freq, s.pw, &st)
		}
		t.Logf("%v total: %v", m, &tot)
	}
}

// noiseEvents runs voice 3 with noise alone for n cycles at frequency f,
// then selects the combination with the frequency stopped and reads OSC3 on
// the next three cycles. Test is held from the start, so the noise register
// begins full.
func noiseEvents(sel byte, f uint16, n int) []refEvent {
	w := func(c uint64, reg, v byte) refEvent { return refEvent{c, true, reg, v} }
	tn := uint64(10 + n)
	return []refEvent{
		w(0, 14, byte(f)), w(0, 15, byte(f>>8)), w(0, 18, ctrlTest),
		w(10, 18, SelNoise<<4),
		w(tn, 14, 0), w(tn, 15, 0), w(tn, 18, sel<<4),
		{tn + 1, false, regOsc3, 0}, {tn + 2, false, regOsc3, 0}, {tn + 3, false, regOsc3, 0},
	}
}

// TestNoiseCombinedAgainstReference compares the first reads after a noise
// combination is selected, where the write-back to the noise register
// happens every cycle. Each case starts from a different register value.
func TestNoiseCombinedAgainstReference(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for _, sel := range []byte{
			SelTriangle | SelNoise, SelSawtooth | SelNoise, SelPulse | SelNoise,
			SelTriangle | SelPulse | SelNoise, SelTriangle | SelSawtooth | SelNoise,
		} {
			var st [3]combStat
			for k := 0; k < 60; k++ {
				f := uint16(0x400 + k*173%0x5000)
				n := 100 + k*997%5900
				evs := noiseEvents(sel, f, n)
				want := refReads(t, m, evs)
				got := chipReads(New(m), evs)
				for i := range want {
					st[i].add(got[i], want[i])
				}
			}
			t.Logf("%v sel %d: read1 %v | read2 %v | read3 %v", m, sel, &st[0], &st[1], &st[2])
		}
	}
}

// frozenNoiseEvents builds n episodes for voice 3. Each refills the noise
// register by toggling test (every release shifts in a one), runs noise
// alone at a random frequency for a random time, stops the oscillator, reads
// the noise output, selects the combination and reads OSC3 on the next
// reads cycles. The oscillator stays frozen, so the reads show the
// combination of one input word and then the write-back into the register.
func frozenNoiseEvents(sel byte, seed int64, n, reads int) []refEvent {
	rng := rand.New(rand.NewSource(seed))
	var evs []refEvent
	w := func(c uint64, reg, v byte) { evs = append(evs, refEvent{c, true, reg, v}) }
	c := uint64(10)
	for range n {
		for range 26 {
			w(c, 18, SelNoise<<4|ctrlTest)
			w(c+2, 18, SelNoise<<4)
			c += 4
		}
		f := uint16(0x2000 + rng.Intn(0xc000))
		w(c, 14, byte(f))
		w(c, 15, byte(f>>8))
		c += uint64(40 + rng.Intn(3000))
		w(c, 14, 0)
		w(c, 15, 0)
		c += 6
		evs = append(evs, refEvent{c, false, regOsc3, 0})
		c++
		w(c, 18, sel<<4)
		for k := 1; k <= reads; k++ {
			evs = append(evs, refEvent{c + uint64(k), false, regOsc3, 0})
		}
		c += uint64(reads) + 1
	}
	return evs
}

// TestFrozenNoiseCombinedAgainstReference compares noise combinations with
// the oscillator frozen at many register values, read by read after the
// selection.
func TestFrozenNoiseCombinedAgainstReference(t *testing.T) {
	const n, reads = 1000, 4
	for _, m := range []Model{Model6581, Model8580} {
		for _, sel := range []byte{
			SelTriangle | SelSawtooth | SelNoise, SelPulse | SelNoise, SelTriangle | SelPulse | SelNoise,
			SelSawtooth | SelPulse | SelNoise, SelTriangle | SelSawtooth | SelPulse | SelNoise,
		} {
			evs := frozenNoiseEvents(sel, int64(sel), n, reads)
			want := refReads(t, m, evs)
			got := chipReads(New(m), evs)
			var st [reads + 1]combStat
			for i := range want {
				st[i%(reads+1)].add(got[i], want[i])
			}
			s := fmt.Sprintf("%v sel %d: noise %v", m, sel, &st[0])
			for k := 1; k <= reads; k++ {
				s += fmt.Sprintf(" | read%d %v", k, &st[k])
			}
			t.Log(s)
		}
	}
}
