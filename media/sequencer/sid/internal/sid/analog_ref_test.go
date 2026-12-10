package sid

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Comparisons against libresidfp 1.3.0 used as a black box. They run only
// when BEATGLOW_SIDREF names the harness directory (the one with sidregs and
// sidrender) and print what they measure. Nothing from the reference is
// stored in the repository.

type regEv struct {
	cyc      uint64
	reg, val byte
}

// refLog is a register log under construction.
type refLog struct{ ev []regEv }

func (l *refLog) w(cyc uint64, reg int, val int) {
	l.ev = append(l.ev, regEv{cyc, byte(reg), byte(val)})
}

// setup writes the same registers at cycle 0 as a convenience.
func (l *refLog) text() string {
	var sb strings.Builder
	for _, e := range l.ev {
		fmt.Fprintf(&sb, "%d W %d %d\n", e.cyc, e.reg, e.val)
	}
	return sb.String()
}

func refDir(t testing.TB) string {
	d := os.Getenv("BEATGLOW_SIDREF")
	if d == "" {
		t.Skip("BEATGLOW_SIDREF not set")
	}
	return d
}

// refRun renders the log with the reference chip, one float per cycle.
func refRun(t testing.TB, m Model, filter bool, l *refLog, total uint64) []float64 {
	dir := refDir(t)
	tmp := t.TempDir()
	log := filepath.Join(tmp, "l.txt")
	if err := os.WriteFile(log, []byte(l.text()), 0o644); err != nil {
		t.Fatal(err)
	}
	last := uint64(0)
	for _, e := range l.ev {
		last = max(last, e.cyc)
	}
	args := []string{"-m", m.String(), "-a", filepath.Join(tmp, "o.raw"), "-F", "-r", "native", "-T", fmt.Sprint(total - last)}
	if !filter {
		args = append(args, "-n")
	}
	args = append(args, log, filepath.Join(tmp, "r.txt"))
	if out, err := exec.Command(filepath.Join(dir, "sidregs"), args...).CombinedOutput(); err != nil {
		t.Fatalf("sidregs: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(tmp, "o.raw"))
	if err != nil {
		t.Fatal(err)
	}
	r := make([]float64, len(raw)/4)
	for i := range r {
		r[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:])))
	}
	return r
}

// tape is the chip's block stream of a log, recorded once so that mixers can
// be replayed over it without running the digital core again.
type tape struct {
	blocks []Block
}

type tapeKey struct {
	l *refLog
	m Model
	n uint64
}

var tapes = map[tapeKey]*tape{}

// recorder keeps copies of the blocks it is given.
type recorder struct{ t *tape }

func (r recorder) MixBlock(b *Block, out []int32) {
	c := *b
	for i := range c.Wave {
		c.Wave[i] = append([]uint16(nil), b.Wave[i]...)
		c.Env[i] = append([]uint8(nil), b.Env[i]...)
	}
	r.t.blocks = append(r.t.blocks, c)
}

func recordTape(m Model, l *refLog, total uint64) *tape {
	k := tapeKey{l, m, total}
	if t := tapes[k]; t != nil {
		return t
	}
	ev := append([]regEv(nil), l.ev...)
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].cyc < ev[j].cyc })
	c := New(m)
	tp := &tape{}
	c.SetMixer(recorder{tp})
	buf := make([]int32, 1<<16)
	run := func(n uint64) {
		for n > 0 {
			k := min(n, 1<<16)
			c.Output(buf[:k])
			n -= k
		}
	}
	for _, e := range ev {
		if e.cyc > c.Cycle() {
			run(e.cyc - c.Cycle())
		}
		c.Write(e.reg, e.val, c.Cycle())
	}
	run(total - c.Cycle())
	tapes[k] = tp
	return tp
}

// ourRun renders the log with a mixer, scaled to float like the reference.
func ourRun(m Model, mx Mixer, l *refLog, total uint64) []float64 {
	tp := recordTape(m, l, total)
	res := make([]float64, 0, total)
	var buf [blockLen]int32
	for i := range tp.blocks {
		b := &tp.blocks[i]
		n := len(b.Wave[0])
		mx.MixBlock(b, buf[:n])
		for _, s := range buf[:n] {
			res = append(res, float64(s)/outScale)
		}
	}
	return res
}

// errDB is the RMS of (got - want) relative to the RMS of want around its
// mean, in dB, over [from, to).
func errDB(want, got []float64, from, to int) float64 {
	var mw float64
	for i := from; i < to; i++ {
		mw += want[i]
	}
	mw /= float64(to - from)
	var se, sw float64
	for i := from; i < to; i++ {
		d := got[i] - want[i]
		se += d * d
		sw += (want[i] - mw) * (want[i] - mw)
	}
	return 10 * math.Log10(se/sw)
}

func meanOf(x []float64, from, to int) float64 {
	var s float64
	for i := from; i < to; i++ {
		s += x[i]
	}
	return s / float64(to-from)
}

func TestRefAlign(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		l := &refLog{}
		l.w(0, 24, 0)
		l.w(0, 5, 0)
		l.w(0, 6, 0xf0)
		l.w(0, 4, 0x41)
		l.w(20000, 24, 15)
		ref := refRun(t, m, true, l, 21000)
		our := ourRun(m, NewAnalogMixer(m), l, 21000)
		for i := 19998; i < 20006; i++ {
			t.Logf("%v %d ref %.5f our %.5f", m, i, ref[i], our[i])
		}
	}
}
