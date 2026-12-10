package mos6526

import (
	"flag"
	"fmt"
	"math/rand"
	"testing"
)

var printGolden = flag.Bool("golden", false, "print the golden trace hashes")

// traceHash drives a chip with random traffic and hashes every read, the IRQ
// output and port B after each access, and the IRQ output in every cycle of
// some stretches. Gaps are short with an occasional long one, so both the
// per-cycle and the bulk paths run. NextEvent is left out: it is a hint that
// may move as long as it is never late, which TestNextEventNeverLate checks.
func traceHash(model Model, clock uint64, seed int64, n int) uint64 {
	c := New(model, clock)
	c.SetTOD(50)
	r := rand.New(rand.NewSource(seed))
	var h uint64 = 14695981039346656037
	mix := func(v uint64) { h = (h ^ v) * 1099511628211 }
	regs := []byte{regTALo, regTAHi, regTBLo, regTBHi, regICR, regICR, regICR, regCRA, regCRB,
		regCRA, regCRB, regSDR, regTODHour, regTODMin, regTODSec, regTOD10ths, regPRB, regPRA, regDDRB}
	var cycle uint64 = 1
	for range n {
		switch r.Intn(8) {
		case 0:
			cycle += uint64(r.Intn(100000))
		case 1, 2:
			cycle++
		default:
			cycle += uint64(r.Intn(60))
		}
		if r.Intn(4) == 0 {
			for range r.Intn(100) {
				cycle++
				c.Advance(cycle)
				if c.IRQ() {
					mix(cycle)
				}
			}
		}
		reg := regs[r.Intn(len(regs))]
		v := byte(r.Intn(256))
		switch reg {
		case regTAHi, regTBHi:
			v &= 3
		case regCRA, regCRB:
			if r.Intn(3) > 0 {
				v |= crStart
			}
		}
		if r.Intn(3) == 0 || reg == regICR && r.Intn(3) != 0 {
			mix(uint64(c.Read(reg, cycle)))
		} else {
			c.Write(reg, v, cycle)
		}
		mix(cycle)
		if c.IRQ() {
			mix(1)
		}
		mix(uint64(c.OutB()))
	}
	return h
}

var goldenTrace = map[string]uint64{
	"6526A/100":    0xab88dbfe7faf6b82,
	"6526A/985248": 0x7e7c9af97d4608f3,
	"6526/100":     0x54debe02a381991d,
	"6526/985248":  0x0975a7098c3cfca8,
}

// TestGoldenTrace pins the chip's observable behavior: reads and IRQ under
// random traffic must stay bit-identical. Guard only; the spec tests are in
// cia_test.go.
func TestGoldenTrace(t *testing.T) {
	for _, m := range models {
		for _, clock := range []uint64{100, 985248} {
			key := fmt.Sprintf("%s/%d", m.name, clock)
			got := traceHash(m.model, clock, int64(clock)+int64(m.model), 200000)
			if *printGolden {
				fmt.Printf("\t%q: %#016x,\n", key, got)
				continue
			}
			if want := goldenTrace[key]; got != want {
				t.Errorf("%s: trace %#016x, want %#016x", key, got, want)
			}
		}
	}
}
