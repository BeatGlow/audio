package pcm

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// forEachPath runs f with the strided path, then with the tiled path for every
// width, then with the platform default.
func forEachPath(t *testing.T, f func(t *testing.T)) {
	type flags [4][5]bool
	saved := flags{tiled, tiledStereo, tiledPack, tiledPackStereo}
	defer func() { tiled, tiledStereo, tiledPack, tiledPackStereo = saved[0], saved[1], saved[2], saved[3] }()
	all := [5]bool{2: true, 3: true, 4: true}
	for _, mode := range []struct {
		name string
		set  flags
	}{
		{"strided", flags{}},
		{"tiled", flags{all, all, all, all}},
		{"default", saved},
	} {
		tiled, tiledStereo, tiledPack, tiledPackStereo = mode.set[0], mode.set[1], mode.set[2], mode.set[3]
		t.Run(mode.name, f)
	}
}

func TestTiledAndStridedMatchReference(t *testing.T) {
	forEachPath(t, func(t *testing.T) {
		t.Run("decode", TestDecodeMatchesReference)
		t.Run("encode", TestEncodeMatchesReference)
	})
}

// TestKernelsMatchGo compares each bulk kernel with its Go form on random
// data for every length from zero to past two blocks, so that the vector
// blocks, the tails and the odd lengths are all covered.
func TestKernelsMatchGo(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	randBytes := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.UintN(256))
		}
		return b
	}
	randInts := func(n int) []int32 {
		s := make([]int32, n)
		for i := range s {
			s[i] = int32(rng.Uint32())
			if i%7 == 0 {
				s[i] = int32(rng.UintN(3)) - 1 // Around zero.
			}
			if i%11 == 0 {
				s[i] = []int32{-1 << 31, 1<<31 - 1, -1 << 23, 1<<23 - 1}[rng.IntN(4)]
			}
		}
		return s
	}
	unpacks := []struct {
		name  string
		width int
		fn    func([]int32, []byte)
		ref   func([]int32, []byte)
	}{
		{"unpack16LE", 2, unpack16LE, goUnpack16LE},
		{"unpack16BE", 2, unpack16BE, goUnpack16BE},
		{"unpack24LE", 3, unpack24LE, goUnpack24LE},
		{"unpack24BE", 3, unpack24BE, goUnpack24BE},
		{"unpack32LE", 4, unpack32LE, goUnpack32LE},
		{"unpack32BE", 4, unpack32BE, goUnpack32BE},
	}
	for _, k := range unpacks {
		for n := 0; n <= 150; n++ {
			// The source may be exactly n samples or longer by up to
			// a block, as it is inside a larger buffer.
			for _, extra := range []int{0, 1, 3, 4, 5, 48} {
				src := randBytes(n*k.width + extra)
				got, want := make([]int32, n), make([]int32, n)
				k.fn(got, src)
				k.ref(want, src)
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("%s n=%d extra=%d: sample %d: got %d, want %d", k.name, n, extra, i, got[i], want[i])
					}
				}
			}
		}
	}
	packs := []struct {
		name  string
		width int
		fn    func([]byte, []int32, uint)
		ref   func([]byte, []int32, uint)
	}{
		{"pack16LE", 2, pack16LE, goPack16LE},
		{"pack16BE", 2, pack16BE, goPack16BE},
		{"pack24LE", 3, pack24LE, goPack24LE},
		{"pack24BE", 3, pack24BE, goPack24BE},
		{"pack32LE", 4, pack32LE, goPack32LE},
		{"pack32BE", 4, pack32BE, goPack32BE},
	}
	for _, k := range packs {
		for n := 0; n <= 150; n++ {
			for _, shift := range []uint{0, 1, 4, 8, 15} {
				for _, extra := range []int{0, 1, 3, 4, 5, 48} {
					src := randInts(n)
					// Poison the whole buffer, bytes past the samples
					// included. A kernel may scribble up to four bytes past
					// its end, but the caller then overwrites them, so
					// compare only the samples.
					got, want := randBytes(n*k.width+extra), make([]byte, n*k.width+extra)
					copy(want, got)
					k.fn(got, src, shift)
					k.ref(want, src, shift)
					if string(got[:n*k.width]) != string(want[:n*k.width]) {
						t.Fatalf("%s n=%d shift=%d extra=%d: bytes differ", k.name, n, shift, extra)
					}
					if extra > 4 && string(got[n*k.width+4:]) != string(want[n*k.width+4:]) {
						t.Fatalf("%s n=%d shift=%d extra=%d: wrote more than four bytes past the end", k.name, n, shift, extra)
					}
				}
			}
		}
	}
	for _, stride := range []int{2, 3, 5, 6, 8} {
		for n := 0; n <= 150; n++ {
			src := randInts(n*stride + 3)
			got, want := make([]int32, n), make([]int32, n)
			gather(got, src, stride)
			goGather(want, src, stride)
			if !slices.Equal(got, want) {
				t.Fatalf("gather stride=%d n=%d differs", stride, n)
			}
			vals := randInts(n)
			dg, dw := randInts(n*stride+3), make([]int32, n*stride+3)
			copy(dw, dg)
			scatter(dg, vals, stride)
			goScatter(dw, vals, stride)
			if !slices.Equal(dg, dw) {
				t.Fatalf("scatter stride=%d n=%d differs", stride, n)
			}
		}
	}
	for n := 0; n <= 150; n++ {
		src := randInts(2 * n)
		l, r, wl, wr := make([]int32, n), make([]int32, n), make([]int32, n), make([]int32, n)
		deinterleave2(l, r, src)
		goDeinterleave2(wl, wr, src)
		if !slices.Equal(l, wl) || !slices.Equal(r, wr) {
			t.Fatalf("deinterleave2 n=%d differs", n)
		}
		left, right := randInts(n), randInts(n)
		got, want := make([]int32, 2*n), make([]int32, 2*n)
		interleave2(got, left, right)
		goInterleave2(want, left, right)
		if !slices.Equal(got, want) {
			t.Fatalf("interleave2 n=%d differs", n)
		}
	}
}
