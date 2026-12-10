package sid

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The tests in this file compare the chip with a reference program that
// drives a bare chip from a cycle-stamped log. They run only when
// BEATGLOW_SIDREF names the reference harness directory (the one holding
// the sidregs tool). No reference output is stored.

func (e refEvent) String() string {
	if e.write {
		return fmt.Sprintf("%d W %d 0x%02x", e.cycle, e.reg, e.val)
	}
	return fmt.Sprintf("%d R %d", e.cycle, e.reg)
}

// refTool returns the reference tool path or skips the test.
func refTool(t testing.TB) string {
	dir := os.Getenv("BEATGLOW_SIDREF")
	if dir == "" {
		t.Skip("BEATGLOW_SIDREF not set")
	}
	p := filepath.Join(dir, "sidregs")
	if _, err := os.Stat(p); err != nil {
		t.Skip("no sidregs in BEATGLOW_SIDREF")
	}
	return p
}

// regRun runs the events against the reference and returns the read values
// in event order.
func regRun(t testing.TB, tool string, m Model, evs []refEvent) []byte {
	dir := t.TempDir()
	logPath, outPath := filepath.Join(dir, "log"), filepath.Join(dir, "reads")
	var sb strings.Builder
	for _, e := range evs {
		sb.WriteString(e.String())
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(logPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(tool, "-m", m.String(), "-n", "-T", "1", logPath, outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("sidregs: %v\n%s", err, out)
	}
	f, err := os.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var reads []byte
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) != 4 {
			continue
		}
		v, err := strconv.Atoi(p[3])
		if err != nil {
			t.Fatalf("bad reference line %q", sc.Text())
		}
		reads = append(reads, byte(v))
	}
	return reads
}

// ownRun applies the events to a fresh chip and returns the read values.
func ownRun(m Model, evs []refEvent) []byte {
	c := New(m)
	var reads []byte
	for _, e := range evs {
		if e.write {
			c.Write(e.reg, e.val, e.cycle)
		} else {
			reads = append(reads, c.Read(e.reg, e.cycle))
		}
	}
	return reads
}

// refDiff compares both and returns the index into evs of the first
// divergent read, or -1.
func refDiff(t testing.TB, tool string, m Model, evs []refEvent) (idx int, want, got byte) {
	ref := regRun(t, tool, m, evs)
	own := ownRun(m, evs)
	if len(ref) != len(own) {
		t.Fatalf("reference returned %d reads, want %d", len(ref), len(own))
	}
	n := 0
	for i, e := range evs {
		if e.write {
			continue
		}
		if ref[n] != own[n] {
			return i, ref[n], own[n]
		}
		n++
	}
	return -1, 0, 0
}

// TestRefLog replays the log file named by BEATGLOW_SIDLOG (a scratch tool
// for investigations) and prints both results where they differ.
func TestRefLog(t *testing.T) {
	tool := refTool(t)
	path := os.Getenv("BEATGLOW_SIDLOG")
	if path == "" {
		t.Skip("BEATGLOW_SIDLOG not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var evs []refEvent
	for _, l := range strings.Split(string(data), "\n") {
		p := strings.Fields(strings.SplitN(l, "#", 2)[0])
		if len(p) < 3 {
			continue
		}
		num := func(s string) uint64 {
			// Decimal or 0x hex.
			v, _ := strconv.ParseUint(s, 0, 64)
			return v
		}
		e := refEvent{cycle: num(p[0]), write: p[1] == "W", reg: byte(num(p[2]))}
		if e.write {
			e.val = byte(num(p[3]))
		}
		evs = append(evs, e)
	}
	for _, m := range []Model{Model6581, Model8580} {
		ref, own := regRun(t, tool, m, evs), ownRun(m, evs)
		n, shown := 0, 0
		for _, e := range evs {
			if e.write {
				continue
			}
			if ref[n] != own[n] && shown < 20 {
				t.Logf("%v %v: ref %d own %d", m, e, ref[n], own[n])
				shown++
			}
			n++
		}
	}
}

// randomSequence builds a random register access sequence. Every voice uses
// at most one waveform: combined waveforms belong to the analog model, and
// they can change the accumulator and the noise register of a voice.
func randomSequence(rng *rand.Rand, n int) []refEvent {
	mask := ctrlMask()
	var evs []refEvent
	cycle := uint64(1 + rng.Intn(50))
	spacing := func() uint64 {
		switch g := rng.Intn(20); {
		case g < 6:
			return uint64(rng.Intn(4))
		case g < 12:
			return uint64(rng.Intn(200))
		case g < 18:
			return uint64(rng.Intn(5000))
		case g < 19:
			return uint64(rng.Intn(40000))
		}
		return uint64(rng.Intn(700000))
	}
	for len(evs) < n {
		// A 6510 store takes at least 4 cycles and two accesses never share a
		// cycle, so events are at least 4 cycles apart.
		cycle += max(spacing(), 4)
		if rng.Intn(3) == 0 {
			// Read of $19 to $1F mostly, sometimes any register.
			r := byte(25 + rng.Intn(7))
			if rng.Intn(6) == 0 {
				r = byte(rng.Intn(32))
			}
			if rng.Intn(3) != 0 {
				r = byte(27 + rng.Intn(2))
			}
			evs = append(evs, refEvent{cycle: cycle, reg: r})
			continue
		}
		v := rng.Intn(3)
		var r int
		var val byte
		switch rng.Intn(14) {
		case 0, 1, 2:
			r, val = rFreqHi, byte(rng.Intn(256))
			if rng.Intn(2) == 0 {
				val &= 0x0f
			}
		case 3:
			r, val = rFreqLo, byte(rng.Intn(256))
		case 4:
			r, val = rPwLo, byte(rng.Intn(256))
		case 5:
			r, val = rPwHi, byte(rng.Intn(256))
			if rng.Intn(3) != 0 {
				val = []byte{0, 0xf, 8, 1}[rng.Intn(4)]
			}
		case 6, 7, 8, 9:
			r, val = rCtrl, byte(rng.Intn(256))
			if rng.Intn(4) != 0 {
				val &^= 0xf0 &^ (0x10 << uint(rng.Intn(4))) // one waveform
			}
			if rng.Intn(3) != 0 {
				val &^= ctrlTest
			}
		case 10, 11:
			r, val = rAD, byte(rng.Intn(256))
			if rng.Intn(2) == 0 {
				val &= 0x33
			}
		case 12:
			r, val = rSR, byte(rng.Intn(256))
		default:
			evs = append(evs, refEvent{cycle: cycle, write: true, reg: byte(21 + rng.Intn(4)), val: byte(rng.Intn(256))})
			continue
		}
		if r == rCtrl {
			val &= mask
		}
		if r == rCtrl {
			if s := val >> 4; s&(s-1) != 0 {
				val = val&0x0f | (s&-s)<<4 // keep the lowest waveform
			}
		}
		evs = append(evs, refEvent{cycle: cycle, write: true, reg: reg(v, r), val: val})
	}
	return evs
}

// ctrlMask returns the control register bits the generator may set. The
// environment variable BEATGLOW_SIDMASK (hex) narrows it while investigating.
func ctrlMask() byte {
	if s := os.Getenv("BEATGLOW_SIDMASK"); s != "" {
		v, _ := strconv.ParseUint(s, 16, 8)
		return byte(v)
	}
	return 0xff
}

// TestRefDifferential runs random register sequences on both models and
// reports the first divergent read. BEATGLOW_SIDSEQ sets the number of
// sequences per model (default 200), BEATGLOW_SIDSEED the first seed.
// BEATGLOW_SIDALL=1 reports every divergent sequence instead of the first
// three, and BEATGLOW_SIDLEN sets the maximum sequence length (default 61).
func TestRefDifferential(t *testing.T) {
	tool := refTool(t)
	n, seed := 200, int64(1)
	if s := os.Getenv("BEATGLOW_SIDSEQ"); s != "" {
		n, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("BEATGLOW_SIDSEED"); s != "" {
		seed, _ = strconv.ParseInt(s, 10, 64)
	}
	all := os.Getenv("BEATGLOW_SIDALL") == "1"
	maxLen := 61
	if s := os.Getenv("BEATGLOW_SIDLEN"); s != "" {
		maxLen, _ = strconv.Atoi(s)
	}
	if maxLen < 13 {
		maxLen = 13
	}
	for _, m := range []Model{Model6581, Model8580} {
		type result struct {
			bad bool
			msg string
		}
		res := make([]result, n)
		var wg sync.WaitGroup
		sem := make(chan struct{}, runtime.GOMAXPROCS(0))
		for i := 0; i < n; i++ {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				rng := rand.New(rand.NewSource(seed + int64(i)))
				evs := randomSequence(rng, 12+rng.Intn(maxLen-11))
				idx, _, _ := refDiff(t, tool, m, evs)
				if idx < 0 {
					return
				}
				evs = shrinkSequence(t, tool, m, evs[:idx+1])
				idx, want, got := refDiff(t, tool, m, evs)
				var sb strings.Builder
				for _, e := range evs[:idx+1] {
					sb.WriteString("\n  " + e.String())
				}
				res[i] = result{true, fmt.Sprintf("%v seed %d: read %v: reference %d, chip %d; sequence:%s", m, seed+int64(i), evs[idx], want, got, sb.String())}
			}()
		}
		wg.Wait()
		bad := 0
		for _, r := range res {
			if r.bad {
				if bad++; all || bad <= 3 {
					t.Error(r.msg)
				}
			}
		}
		t.Logf("%v: %d sequences, %d diverge", m, n, bad)
	}
}

// shrinkSequence drops events while the chip still diverges from the
// reference, so a failure reads as a short sequence.
func shrinkSequence(t testing.TB, tool string, m Model, evs []refEvent) []refEvent {
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(evs); i++ {
			try := append(append([]refEvent(nil), evs[:i]...), evs[i+1:]...)
			if idx, _, _ := refDiff(t, tool, m, try); idx >= 0 {
				evs, changed = try, true
				i--
			}
		}
	}
	return evs
}
