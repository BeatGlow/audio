package sid

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/rand"
	"testing"
)

// goldenRun drives a chip with a fixed random stream of register writes,
// register reads, fast-forwards and Output calls, and hashes every sample
// and read value together with the final state. The stream depends only on
// the seed, never on the chip, so the hash pins the exact output.
func goldenRun(m Model, seed int64) string {
	rng := rand.New(rand.NewSource(seed*131 + int64(m)))
	c := New(m)
	c.SetCombiner(CombineAND)
	c.SetMixer(LinearMixer{})
	h := sha256.New()
	var tmp [4]byte
	put := func(v uint32) {
		binary.LittleEndian.PutUint32(tmp[:], v)
		h.Write(tmp[:])
	}
	c.Write(regModeVol, 0x0f, 0)
	for op := 0; op < 400; op++ {
		switch g := rng.Intn(12); {
		case g < 6:
			n := rng.Intn(700)
			if rng.Intn(8) == 0 {
				n = rng.Intn(30000)
			}
			buf := make([]int32, n)
			c.Output(buf)
			for _, s := range buf {
				put(uint32(s))
			}
		case g < 8:
			c.Clock(uint64(rng.Intn(5000)))
		case g < 9:
			put(uint32(c.Read(regOsc3, c.Cycle())))
			put(uint32(c.Read(regEnv3, c.Cycle())))
		case g < 10:
			c.Write(regModeVol, byte(rng.Intn(256)), c.Cycle())
		case g < 11:
			c.Write(byte(regFilterLo+rng.Intn(3)), byte(rng.Intn(256)), c.Cycle())
		}
		randomWrite(rng, []*Chip{c}, c.Cycle())
	}
	put(uint32(c.Cycle()))
	for i := range c.v {
		put(c.v[i].acc)
		put(c.v[i].lfsr)
		put(uint32(c.v[i].env.level))
		put(uint32(c.v[i].env.rate))
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// TestOutputGolden pins Output to hashes of the digital core validated
// against the reference chip. A change here means the samples changed.
// Guard only; the spec tests are in chip_test.go, rules_test.go and
// output_test.go.
func TestOutputGolden(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for seed := int64(1); seed <= int64(len(goldenHashes[m])); seed++ {
			got := goldenRun(m, seed)
			if want := goldenHashes[m][seed-1]; got != want {
				t.Errorf("%v seed %d: hash %s, want %s", m, seed, got, want)
			}
		}
	}
}

var goldenHashes = [2][]string{
	Model6581: {
		"d0026c2e731dee53f95eaa987ba35c71",
		"fdacba9d1eb4ce472843884a8a45acee",
		"833e3ad189229962f5958df5f77c66b5",
		"ca6aa649368f8b92e90efec754b09d76",
		"2fb9c95543a14bc0355ee2b896f14aa6",
		"71a3ee924580c62a6da8df7b9389888c",
		"52acfa6fcd4ca833520b0c3e74e81208",
		"aee700aeb9054a65048a44ee11b8b289",
	},
	Model8580: {
		"3ce3e44511e2f7c58d6e8ebfb9b7f9f1",
		"eafa2b508c346f9943ff28e15ab14637",
		"65387c5ca97767fceeaa95bc5229b4ba",
		"9b297887b3137796008b685bfa79b4a9",
		"906060068cf19cb4bc61448e11be2a29",
		"d1a3176d53a9fbd7af2efeed2adb9f70",
		"505bcb822cf7f706e0abb76b9b030fc7",
		"d990fa915688e087e5bc4b4ec636b918",
	},
}
