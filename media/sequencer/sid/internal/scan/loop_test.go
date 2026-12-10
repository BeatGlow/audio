package scan

import (
	"math/rand"
	"testing"
)

// refLoop is the plain detector: it compares every period with every slice.
// It is slow and obviously right, so it checks the shingle detector.
type refLoop struct {
	d   *loopDetector
	run []int32
}

func newRefLoop(d *loopDetector) *refLoop {
	return &refLoop{d: d, run: make([]int32, d.maxP+1)}
}

func (r *refLoop) add(h uint64, pos, cycles uint64) (start, period uint64, ok bool) {
	d := r.d
	if len(d.cum) == 0 {
		d.cum = append(d.cum, pos)
	}
	n := len(d.hashes)
	d.hashes = append(d.hashes, h)
	d.cum = append(d.cum, pos+cycles)
	hs := d.hashes
	found := 0
	for p := min(d.maxP, n); p >= 1; p-- {
		if hs[n-p] != h {
			r.run[p] = 0
			continue
		}
		r.run[p]++
		if p >= d.minPeriod && int(r.run[p]) == d.need(p) && d.distinct(n-int(r.run[p])-p+1, p) {
			found = p
		}
	}
	if found == 0 {
		return 0, 0, false
	}
	s := n - int(r.run[found]) - found + 1
	return d.cum[s], d.cum[s+found] - d.cum[s], true
}

// stream builds slice hashes: an intro, then a block of period slices that
// repeats, with some slices of the block drawn from a small alphabet (as the
// empty frames of a real tune are), and noise after the loop ends.
func stream(rng *rand.Rand, intro, period, copies, tail int) []uint64 {
	block := make([]uint64, period)
	for i := range block {
		if rng.Intn(3) == 0 {
			block[i] = uint64(rng.Intn(3))
		} else {
			block[i] = rng.Uint64()
		}
	}
	var hs []uint64
	for i := 0; i < intro; i++ {
		hs = append(hs, rng.Uint64())
	}
	for c := 0; c < copies; c++ {
		hs = append(hs, block...)
	}
	for i := 0; i < tail; i++ {
		hs = append(hs, rng.Uint64())
	}
	return hs
}

func TestLoopDetectorMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	const frame = 19656
	cfg := Config{Limit: 10 * 60e9}
	cfg.fill()
	for i := 0; i < 40; i++ {
		intro := rng.Intn(600)
		period := 120 + rng.Intn(1500)
		copies := 1 + rng.Intn(5)
		hs := stream(rng, intro, period, copies, rng.Intn(500))
		fast := newLoopDetector(cfg, frame)
		ref := newRefLoop(newLoopDetector(cfg, frame))
		for n, h := range hs {
			pos := uint64(n) * frame
			s1, p1, ok1 := fast.add(h, pos, frame)
			s2, p2, ok2 := ref.add(h, pos, frame)
			if ok1 != ok2 || s1 != s2 || p1 != p2 {
				t.Fatalf("case %d (intro %d period %d copies %d), slice %d: got (%d,%d,%v), reference (%d,%d,%v)",
					i, intro, period, copies, n, s1/frame, p1/frame, ok1, s2/frame, p2/frame, ok2)
			}
			if ok2 {
				break
			}
		}
	}
}
