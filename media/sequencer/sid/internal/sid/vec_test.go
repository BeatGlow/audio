package sid

import (
	"math/rand"
	"slices"
	"testing"
)

func TestGeneratorsAgainstGo(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for n := 0; n < 3000; n++ {
		size := rng.Intn(blockLen + 1)
		a := uint32(rng.Intn(1 << 24))
		f := uint32(rng.Intn(1 << 16))
		if rng.Intn(5) == 0 {
			f = uint32(rng.Intn(4))
		}
		r, rf := uint32(0), uint32(0)
		if rng.Intn(2) == 0 {
			r, rf = uint32(rng.Intn(1<<24)), uint32(rng.Intn(1<<16))
		}
		pw := uint16(rng.Intn(0x1000))
		got, want := make([]uint16, size), make([]uint16, size)

		genSawtooth(got, a, f)
		genSawtoothGo(want, a, f)
		if !slices.Equal(got, want) {
			t.Fatalf("sawtooth a=%x f=%x n=%d differs", a, f, size)
		}
		genTriangle(got, a, f, r, rf)
		genTriangleGo(want, a, f, r, rf)
		if !slices.Equal(got, want) {
			t.Fatalf("triangle a=%x f=%x r=%x rf=%x n=%d differs", a, f, r, rf, size)
		}
		genPulse(got, a, f, pw)
		genPulseGo(want, a, f, pw)
		if !slices.Equal(got, want) {
			t.Fatalf("pulse a=%x f=%x pw=%x n=%d differs", a, f, pw, size)
		}
	}
}

// TestGeneratorsAgainstWave checks the generators against the per-cycle
// definition in [Chip.wave].
func TestGeneratorsAgainstWave(t *testing.T) {
	rng := rand.New(rand.NewSource(12))
	for n := 0; n < 300; n++ {
		c := New(Model6581)
		for i := range c.v {
			c.v[i].acc = uint32(rng.Intn(1 << 24))
			c.v[i].freq = uint16(rng.Intn(1 << 16))
			c.v[i].pw = uint16(rng.Intn(0x1000))
		}
		size := 1 + rng.Intn(100)
		for _, sel := range []byte{SelTriangle, SelSawtooth, SelPulse} {
			ring := byte(rng.Intn(2)) << 2
			c.v[1].ctrl = sel<<4 | ring
			c.v[1].lastCtrl, c.v[1].pwSnap = c.v[1].ctrl, c.v[1].pw
			got := make([]uint16, size)
			v := &c.v[1]
			switch sel {
			case SelTriangle:
				src := &c.v[0]
				var r, rf uint32
				if ring != 0 {
					// The ring term is the complement of the source.
					r, rf = ^src.acc&accMask, -uint32(src.freq)&accMask
				}
				genTriangle(got, v.acc, uint32(v.freq), r, rf)
			case SelSawtooth:
				genSawtooth(got, v.acc, uint32(v.freq))
			default:
				// The comparator is registered: the first sample compares the
				// accumulator before the clock.
				genPulse(got, (v.acc-uint32(v.freq))&accMask, uint32(v.freq), v.pw)
			}
			ref := New(Model6581)
			ref.v = c.v
			for i := range got {
				refStep(ref, ref.now+1)
				if w := ref.wave(1, false); w != got[i] {
					t.Fatalf("sel %d ring %d sample %d: %x, want %x", sel, ring, i, got[i], w)
				}
			}
		}
	}
}

func TestMixBlockSizes(t *testing.T) {
	rng := rand.New(rand.NewSource(13))
	var b Block
	for i := range b.Wave {
		b.Wave[i] = make([]uint16, blockLen)
		b.Env[i] = make([]uint8, blockLen)
	}
	for round := 0; round < 500; round++ {
		n := rng.Intn(blockLen + 1)
		b.Volume = uint8(rng.Intn(16))
		b.Mode = uint8(rng.Intn(16))
		b.Route = uint8(rng.Intn(16))
		for v := range b.Wave {
			for i := range b.Wave[v] {
				b.Wave[v][i] = uint16(rng.Intn(0x1000))
				b.Env[v][i] = uint8(rng.Intn(256))
				if rng.Intn(8) == 0 {
					b.Wave[v][i], b.Env[v][i] = 0xfff, 255
				}
			}
		}
		out := make([]int32, n)
		LinearMixer{}.MixBlock(&b, out)
		for i := range out {
			f := Frame{Volume: b.Volume, Mode: b.Mode, Route: b.Route}
			for v := range f.Wave {
				f.Wave[v], f.Env[v] = b.Wave[v][i], b.Env[v][i]
			}
			if want := (LinearMixer{}).Mix(&f); out[i] != want {
				t.Fatalf("round %d n %d sample %d: %d, want %d", round, n, i, out[i], want)
			}
		}
	}
}

func TestFill(t *testing.T) {
	rng := rand.New(rand.NewSource(14))
	for n := 0; n < 2000; n++ {
		size := rng.Intn(blockLen + 1)
		x := uint16(rng.Intn(0x10000))
		d16 := make([]uint16, size+2)
		fill16(d16[1:size+1], x)
		d8 := make([]uint8, size+2)
		fill8(d8[1:size+1], uint8(x))
		if d16[0] != 0 || d16[size+1] != 0 || d8[0] != 0 || d8[size+1] != 0 {
			t.Fatalf("fill wrote outside of %d elements", size)
		}
		for i := 1; i <= size; i++ {
			if d16[i] != x || d8[i] != uint8(x) {
				t.Fatalf("fill of %d elements: index %d is %x and %x, want %x", size, i, d16[i], d8[i], x)
			}
		}
	}
}
