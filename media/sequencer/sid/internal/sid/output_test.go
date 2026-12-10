package sid

import (
	"math/rand"
	"testing"
)

// xorCombine is a combiner that is not an AND, so the array fast path of
// the default combiner cannot stand in for it.
func xorCombine(m Model, sel uint8, w Waves) uint16 {
	r := uint16(w.Triangle) ^ w.Sawtooth<<1 ^ w.Pulse>>1 ^ w.Noise
	if m == Model8580 {
		r = ^r
	}
	return r & 0xfff
}

// refOutput is the per-cycle definition of Output: step one cycle, take the
// frame, mix it.
func refOutput(c *Chip, buf []int32) {
	m := LinearMixer{}
	for i := range buf {
		refStep(c, c.now+1)
		c.fill(&c.frame)
		buf[i] = m.Mix(&c.frame)
	}
}

// TestOutputEqualsStep compares Output with the per-cycle definition over
// random register streams, with the default, the AND and a custom combiner.
func TestOutputEqualsStep(t *testing.T) {
	for ci, custom := range []Combiner{nil, CombineAND, xorCombine} {
		for _, m := range []Model{Model6581, Model8580} {
			for seed := int64(1); seed <= 40; seed++ {
				rng := rand.New(rand.NewSource(seed*17 + int64(m)))
				a, b := New(m), New(m)
				a.SetMixer(LinearMixer{})
				a.SetCombiner(custom)
				b.SetCombiner(custom)
				for _, c := range []*Chip{a, b} {
					c.Write(regModeVol, 0x0f, 0)
				}
				for op := 0; op < 30; op++ {
					n := rng.Intn(1500)
					if rng.Intn(10) == 0 {
						n = rng.Intn(20000)
					}
					got, want := make([]int32, n), make([]int32, n)
					a.Output(got)
					refOutput(b, want)
					for i := range got {
						if got[i] != want[i] {
							t.Fatalf("combiner %d %v seed %d op %d: sample %d is %d, want %d",
								ci, m, seed, op, i, got[i], want[i])
						}
					}
					if !sameState(a, b) {
						t.Fatalf("combiner %d %v seed %d op %d: state differs\ngot  %+v\nwant %+v",
							ci, m, seed, op, a.v, b.v)
					}
					if rng.Intn(4) == 0 {
						v := byte(rng.Intn(256))
						a.Write(regModeVol, v, a.Cycle())
						b.Write(regModeVol, v, b.Cycle())
					}
					randomWrite(rng, []*Chip{a, b}, a.Cycle())
				}
			}
		}
	}
}

// recordMixer keeps the blocks it is given.
type recordMixer struct {
	cycles []uint64
	lens   []int
}

func (r *recordMixer) MixBlock(b *Block, out []int32) {
	r.cycles = append(r.cycles, b.Cycle)
	r.lens = append(r.lens, len(out))
	for i := range b.Wave {
		if len(b.Wave[i]) != len(out) || len(b.Env[i]) != len(out) {
			panic("block slice length")
		}
	}
	for i := range out {
		out[i] = int32(b.Cycle) + int32(i)
	}
}

func TestBlocks(t *testing.T) {
	c := New(Model6581)
	r := &recordMixer{}
	c.SetMixer(r)
	buf := make([]int32, 3*blockLen+7)
	c.Output(buf)
	for i := range buf {
		if buf[i] != int32(i+1) {
			t.Fatalf("sample %d is %d", i, buf[i])
		}
	}
	c.Output(buf[:5])
	var next uint64 = 1
	for i, n := range r.lens {
		if r.cycles[i] != next {
			t.Errorf("block %d starts at cycle %d, want %d", i, r.cycles[i], next)
		}
		if n > blockLen {
			t.Errorf("block %d has %d cycles", i, n)
		}
		next += uint64(n)
	}
	if next != c.Cycle()+1 || c.Cycle() != uint64(len(buf)+5) {
		t.Errorf("blocks end at %d, chip at %d", next, c.Cycle())
	}
	c.SetMixer(nil)
	c.Output(buf[:1])
}

func TestMixBlockEqualsMix(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	const n = 100
	var b Block
	for i := range b.Wave {
		b.Wave[i] = make([]uint16, n)
		b.Env[i] = make([]uint8, n)
	}
	out := make([]int32, n)
	for round := 0; round < 200; round++ {
		b.Volume = uint8(rng.Intn(16))
		b.Mode = uint8(rng.Intn(16))
		b.Route = uint8(rng.Intn(16))
		for v := range b.Wave {
			for i := 0; i < n; i++ {
				b.Wave[v][i] = uint16(rng.Intn(0x1000))
				b.Env[v][i] = uint8(rng.Intn(256))
			}
		}
		LinearMixer{}.MixBlock(&b, out)
		for i := range out {
			f := Frame{Volume: b.Volume, Mode: b.Mode, Route: b.Route}
			for v := range f.Wave {
				f.Wave[v], f.Env[v] = b.Wave[v][i], b.Env[v][i]
			}
			if want := (LinearMixer{}).Mix(&f); out[i] != want {
				t.Fatalf("round %d sample %d: %d, want %d", round, i, out[i], want)
			}
		}
	}
}

func TestNoiseBitsAgainstTaps(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for n := 0; n < 20000; n++ {
		s := uint32(rng.Intn(lfsrMask + 1))
		out := uint16(rng.Intn(0x1000))
		var o uint16
		for k, tap := range noiseTaps {
			o |= uint16((s>>tap)&1) << (11 - uint(k))
		}
		if got := noiseOut(s); got != o {
			t.Fatalf("noiseOut(%x) = %x, want %x", s, got, o)
		}
		want := s
		for k, tap := range noiseTaps {
			if out>>(11-uint(k))&1 == 0 {
				want &^= 1 << tap
			}
		}
		if got := pullLow(s, out); got != want {
			t.Fatalf("pullLow(%x, %x) = %x, want %x", s, out, got, want)
		}
	}
}

func TestLFSRAdvance(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	for n := 0; n < 3000; n++ {
		s := uint32(rng.Intn(lfsrMask + 1))
		k := uint64(rng.Intn(80))
		want := s
		for i := uint64(0); i < k; i++ {
			want = lfsrNext(want)
		}
		if got := lfsrAdvance(s, k); got != want {
			t.Fatalf("lfsrAdvance(%x, %d) = %x, want %x", s, k, got, want)
		}
	}
}

// TestEnvelopeAdvance compares advance with single steps from random
// envelope states, including a rate counter above the period.
func TestEnvelopeAdvance(t *testing.T) {
	rng := rand.New(rand.NewSource(8))
	for n := 0; n < 20000; n++ {
		e := envelope{
			state:   uint8(rng.Intn(3)),
			level:   uint8(rng.Intn(256)),
			rate:    uint16(rng.Intn(rateMask + 1)),
			exp:     uint8(rng.Intn(40)),
			attack:  uint8(rng.Intn(16)),
			decay:   uint8(rng.Intn(16)),
			release: uint8(rng.Intn(16)),
			sustain: uint8(rng.Intn(16)) * 17,
		}
		e.setRates()
		switch rng.Intn(4) {
		case 0:
			e.level = uint8(rng.Intn(4))
		case 1:
			e.level = e.sustain + uint8(rng.Intn(3)) - 1
		case 2:
			e.rate = uint16(rng.Intn(200))
		}
		if rng.Intn(3) == 0 {
			e.attack, e.decay, e.release = uint8(rng.Intn(5)), uint8(rng.Intn(5)), uint8(rng.Intn(5))
			e.setRates()
		}
		k := uint64(rng.Intn(5000))
		if rng.Intn(6) == 0 {
			k = uint64(rng.Intn(400000))
		}
		e.pstate = e.state
		e.expP = []uint8{1, 2, 4, 8, 16, 30}[rng.Intn(6)]
		got, want := e, e
		got.advance(k)
		for i := uint64(0); i < k; i++ {
			want.step()
		}
		if got != want {
			t.Fatalf("advance(%d) from %+v\ngot  %+v\nwant %+v", k, e, got, want)
		}
	}
}
