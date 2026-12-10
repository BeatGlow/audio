package vic

import (
	"flag"
	"fmt"
	"math/rand"
	"testing"
)

var printGolden = flag.Bool("golden", false, "print the golden trace hashes")

// traceHash drives a chip with random register traffic and hashes every
// read, BA and IRQ. Between accesses it jumps ahead or polls BA cycle by
// cycle, as a stalled CPU does. NextEvent is left out: it is a hint that
// may move earlier or later as long as it is never late, which
// TestNextEventProperty checks.
func traceHash(model Model, seed int64, n int) uint64 {
	c := New(model)
	r := rand.New(rand.NewSource(seed))
	var h uint64 = 14695981039346656037
	mix := func(v uint64) { h = (h ^ v) * 1099511628211 }
	frame := uint64(model.FrameCycles())
	var cycle uint64
	for range n {
		switch r.Intn(5) {
		case 0:
			cycle += uint64(r.Int63n(int64(3 * frame)))
		case 1:
			for range r.Intn(80) {
				cycle++
				if c.BA(cycle) {
					mix(cycle)
				}
			}
		default:
			cycle += uint64(r.Intn(70))
		}
		if r.Intn(3) == 0 {
			mix(uint64(c.Read(byte(r.Intn(64)), cycle)))
		} else {
			randomOp(r, model, c, cycle)
		}
		mix(cycle)
		if c.BA(cycle) {
			mix(1)
		}
		if c.IRQ() {
			mix(2)
		}
	}
	return h
}

var goldenTrace = map[string]uint64{
	"6569":     0xe457c28bdf9551ad,
	"6567R8":   0x0fddf59b7935a82e,
	"6567R56A": 0x3daa0aa992b58de3,
}

// TestGoldenTrace pins the chip's observable behavior: reads, BA and IRQ
// under random traffic must stay bit-identical. Guard only; the spec tests
// are in vic_test.go.
func TestGoldenTrace(t *testing.T) {
	for _, m := range models {
		got := traceHash(m.model, int64(m.model)+11, 100000)
		if *printGolden {
			fmt.Printf("\t%q: %#016x,\n", m.name, got)
			continue
		}
		if want := goldenTrace[m.name]; got != want {
			t.Errorf("%s: trace %#016x, want %#016x", m.name, got, want)
		}
	}
}
