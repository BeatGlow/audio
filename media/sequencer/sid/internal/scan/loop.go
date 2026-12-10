package scan

// Loop candidates come from shingles: the hash of the last shingleLen slice
// hashes. A shingle that has occurred before, at most maxAnchors times,
// proposes the distance to each earlier occurrence as a period. A live
// period stays live while every new slice matches the slice one period back,
// so a pattern that repeats is followed for the cost of one comparison per
// slice and a chance match dies at once.
const (
	shingleLen = 8
	maxAnchors = 16
)

// loopDetector finds the smallest period P for which the slice hashes repeat.
// run[P] is the number of consecutive slices, ending at the latest, whose hash
// equals the hash P slices earlier, for the live periods; it is 0 for the rest.
type loopDetector struct {
	hashes []uint64
	cum    []uint64 // cycle at the start of slice i; one entry ahead of hashes
	run    []int32
	live   []int32
	pos    map[uint64][]int32 // shingle hash to the slices that ended with it

	copies             int
	minSpan, minPeriod int // in slices
	minDistinct        int
	maxP               int
}

func newLoopDetector(cfg Config, frame uint64) *loopDetector {
	slices := func(c uint64) int { return int((c + frame - 1) / frame) }
	d := &loopDetector{
		copies:      cfg.Copies,
		minSpan:     slices(cfg.cycles(cfg.MinSpan)),
		minPeriod:   max(1, slices(cfg.cycles(cfg.MinPeriod))),
		minDistinct: cfg.MinDistinct,
		pos:         make(map[uint64][]int32),
	}
	d.maxP = slices(cfg.cycles(cfg.Limit)) / d.copies
	d.run = make([]int32, d.maxP+1)
	return d
}

// need is the run length at which a period of p slices is a loop.
func (d *loopDetector) need(p int) int {
	return max((d.copies-1)*p, d.minSpan-p)
}

// add appends a slice of the given hash that starts at cycle pos and lasts
// cycles. It returns the start and the period of a loop, in cycles.
func (d *loopDetector) add(h, pos, cycles uint64) (start, period uint64, ok bool) {
	if len(d.cum) == 0 {
		d.cum = append(d.cum, pos)
	}
	n := len(d.hashes)
	d.hashes = append(d.hashes, h)
	d.cum = append(d.cum, pos+cycles)
	hs := d.hashes
	found := 0
	check := func(p int) {
		if p >= d.minPeriod && (found == 0 || p < found) && d.distinct(n-int(d.run[p])-p+1, p) {
			found = p
		}
	}

	live := d.live[:0]
	for _, p := range d.live {
		if hs[n-int(p)] != h {
			d.run[p] = 0
			continue
		}
		d.run[p]++
		live = append(live, p)
		if int(d.run[p]) == d.need(int(p)) {
			check(int(p))
		}
	}
	d.live = live

	if n >= shingleLen-1 {
		key := uint64(14695981039346656037)
		for _, x := range hs[n-shingleLen+1:] {
			key = (key ^ x) * 1099511628211
		}
		prev := d.pos[key]
		if len(prev) <= maxAnchors {
			for _, j := range prev {
				p := n - int(j)
				if p > d.maxP || d.run[p] != 0 {
					continue
				}
				r := 0
				for k := 0; n-k-p >= 0 && hs[n-k] == hs[n-k-p]; k++ {
					r++
				}
				d.run[p] = int32(r)
				d.live = append(d.live, int32(p))
				if r >= d.need(p) {
					check(p)
				}
			}
			d.pos[key] = append(prev, int32(n))
		}
	}
	if found == 0 {
		return 0, 0, false
	}
	s := n - int(d.run[found]) - found + 1
	return d.cum[s], d.cum[s+found] - d.cum[s], true
}

// distinct reports whether the period of p slices from s holds enough
// different hashes.
func (d *loopDetector) distinct(s, p int) bool {
	seen := make(map[uint64]struct{}, d.minDistinct)
	for _, h := range d.hashes[s : s+p] {
		seen[h] = struct{}{}
		if len(seen) >= d.minDistinct {
			return true
		}
	}
	return false
}
