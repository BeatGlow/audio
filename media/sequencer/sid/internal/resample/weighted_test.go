package resample

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func processWeighted(r *Resampler, w []int32, chips [][]int32, sizes *rand.Rand) []float32 {
	var dst []float32
	for pos := 0; pos < len(chips[0]); {
		n := len(chips[0]) - pos
		if sizes != nil {
			n = min(n, 1+sizes.IntN(5000))
		}
		part := make([][]int32, len(chips))
		for c := range chips {
			part[c] = chips[c][pos : pos+n]
		}
		dst = r.ProcessWeighted(dst, w, part...)
		pos += n
	}
	return dst
}

func TestWeightedUnityEqualsProcess(t *testing.T) {
	chips := randomChips(200000, 3, 4)
	want := process(newResampler(t, palHz, 48000), chips, nil)
	got := processWeighted(newResampler(t, palHz, 48000), []int32{WeightOne, WeightOne, WeightOne}, chips, nil)
	if !slices.Equal(got, want) {
		t.Fatal("unity weights differ from the plain sum")
	}
}

func TestWeightedSingleChipIsThatChip(t *testing.T) {
	chips := randomChips(200000, 3, 5)
	want := process(newResampler(t, palHz, 48000), chips[1:2], nil)
	for _, w := range [][]int32{{0, WeightOne, 0}} {
		got := processWeighted(newResampler(t, palHz, 48000), w, chips, nil)
		if !slices.Equal(got, want) {
			t.Fatalf("weights %v differ from the chip alone", w)
		}
	}
	// No weight at all is silence.
	for _, v := range processWeighted(newResampler(t, palHz, 48000), []int32{0, 0, 0}, chips, nil) {
		if v != 0 {
			t.Fatal("zero weights are not silent")
		}
	}
}

func TestWeightsScaleTheirChips(t *testing.T) {
	chips := randomChips(200000, 2, 6)
	gains := []float64{0.7071, 0.25}
	w := []int32{Weight(gains[0]), Weight(gains[1])}
	got := processWeighted(newResampler(t, palHz, 48000), w, chips, nil)
	// The reference scales in float and filters each chip alone.
	want := make([]float64, len(got))
	for c := range chips {
		y := process(newResampler(t, palHz, 48000), chips[c:c+1], nil)
		for i := range want {
			want[i] += float64(w[c]) / WeightOne * float64(y[i])
		}
	}
	for i, v := range got {
		// Rounding the weighted sum to an integer sample adds half an LSB.
		if math.Abs(float64(v)-want[i]) > 1.5 {
			t.Fatalf("frame %d: %v, want %.2f", i, v, want[i])
		}
	}
}

func TestWeightedIgnoresChunking(t *testing.T) {
	chips := randomChips(300000, 3, 7)
	w := []int32{Weight(1), Weight(0.7071), Weight(0.3)}
	want := processWeighted(newResampler(t, palHz, 48000), w, chips, nil)
	got := processWeighted(newResampler(t, palHz, 48000), w, chips, rand.New(rand.NewPCG(2, 3)))
	if !slices.Equal(got, want) {
		t.Fatal("output depends on how the input is split")
	}
}

func TestWeightedRejectsMismatches(t *testing.T) {
	r := newResampler(t, palHz, 48000)
	for name, f := range map[string]func(){
		"weights": func() { r.ProcessWeighted(nil, []int32{WeightOne}, make([]int32, 8), make([]int32, 8)) },
		"lengths": func() { r.ProcessWeighted(nil, []int32{1, 1}, make([]int32, 8), make([]int32, 9)) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

// BenchmarkStereoPaths compares two ways to turn chips into two channels at
// pan gains of a three-chip tune (left, center, right at full width), and
// the mono mix for reference. "sums" feeds each channel its own resampler
// with the weighted chip sum at the clock rate. "perchip" decimates every
// chip once with the CIC stage, weights at the intermediate rate and runs
// one sinc stage per channel.
func BenchmarkStereoPaths(b *testing.B) {
	for _, n := range []int{2, 3} {
		chips := randomChips(1<<16, n, 9)
		var wl, wr []float64
		if n == 2 {
			wl, wr = []float64{1, 0}, []float64{0, 1}
		} else {
			wl, wr = []float64{1, 0.7071, 0}, []float64{0, 0.7071, 1}
		}
		report := func(b *testing.B) {
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(len(chips[0])), "ns/clock")
		}
		b.Run(fmt.Sprintf("%dsid/mono", n), func(b *testing.B) {
			r := newResampler(b, palHz, 48000)
			dst := make([]float32, 0, 1<<14)
			for b.Loop() {
				dst = r.Process(dst[:0], chips...)
			}
			report(b)
		})
		b.Run(fmt.Sprintf("%dsid/sums", n), func(b *testing.B) {
			l, r := newResampler(b, palHz, 48000), newResampler(b, palHz, 48000)
			var ww [2][]int32
			for i := range n {
				ww[0] = append(ww[0], Weight(wl[i]))
				ww[1] = append(ww[1], Weight(wr[i]))
			}
			dl, dr := make([]float32, 0, 1<<14), make([]float32, 0, 1<<14)
			for b.Loop() {
				dl = l.ProcessWeighted(dl[:0], ww[0], chips...)
				dr = r.ProcessWeighted(dr[:0], ww[1], chips...)
			}
			report(b)
		})
		b.Run(fmt.Sprintf("%dsid/perchip", n), func(b *testing.B) {
			l, r := newResampler(b, palHz, 48000), newResampler(b, palHz, 48000)
			per := make([]*Resampler, n)
			mids := make([][]float32, n)
			for i := range per {
				per[i] = newResampler(b, palHz, 48000)
			}
			var ml, mr []float32
			dl, dr := make([]float32, 0, 1<<14), make([]float32, 0, 1<<14)
			for b.Loop() {
				for i, p := range per {
					mids[i] = p.cic.Process(mids[i][:0], chips[i])
				}
				ml, mr = ml[:0], mr[:0]
				for j := range mids[0] {
					var a, c float32
					for i := range n {
						a += float32(wl[i]) * mids[i][j]
						c += float32(wr[i]) * mids[i][j]
					}
					ml, mr = append(ml, a), append(mr, c)
				}
				dl = l.sinc.Append(dl[:0], ml)
				dr = r.sinc.Append(dr[:0], mr)
			}
			report(b)
		})
	}
}
