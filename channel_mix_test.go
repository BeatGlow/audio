package audio

import (
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"testing"
)

// referenceMix is the plain per-sample loop: each product rounded to float64
// and added in term order from zero. The kernels must give identical samples.
func referenceMix[T Sample](planes Buffer[T], terms []channelTerm, center, scale float64, float bool, n int) []T {
	dst := make([]T, n)
	switch {
	case len(terms) == 0:
		for i := range dst {
			dst[i] = T(center)
		}
	case len(terms) == 1 && terms[0].gain == 1:
		copy(dst, planes[terms[0].channel][:n])
	case float:
		for i := range dst {
			var sum float64
			for _, term := range terms {
				sum += float64(float64(planes[term.channel][i]) * term.gain)
			}
			dst[i] = T(sum)
		}
	default:
		for i := range dst {
			var sum float64
			for _, term := range terms {
				sum += float64((float64(planes[term.channel][i]) - center) * term.gain)
			}
			dst[i] = T(roundPCM(sum, scale, center))
		}
	}
	return dst
}

func checkMixKernels[T Sample](t *testing.T, enc Encoding, sample func(*rand.Rand) T) {
	t.Helper()
	rng := rand.New(rand.NewPCG(1, 2))
	const channels, frames = 6, 300
	// One block of planes, laid out as sourceRead does, so the vector
	// kernels run where the CPU has them.
	data := make([]T, channels*frames)
	planes := make(Buffer[T], channels)
	for ch := range planes {
		planes[ch] = data[ch*frames : (ch+1)*frames]
		for i := range planes[ch] {
			planes[ch][i] = sample(rng)
		}
	}
	center, scale := pcmLevel(enc)
	s := &channelSource[T]{center: center, scale: scale, format: Format{Encoding: enc}}
	s.input.planes = planes
	s.input.data = data
	s.input.stride = frames
	s.acc = make([]float64, frames)
	gains := []float64{1, 0.7071067811865476, -0.5, 0.41421356237309503, 0.29289321881345254, 1.5}
	for count := 0; count <= channels; count++ {
		for trial := range 20 {
			terms := make([]channelTerm, count)
			for i := range terms {
				terms[i] = channelTerm{channel: rng.IntN(channels), gain: gains[(i+trial)%len(gains)]}
			}
			for _, n := range []int{0, 1, 7, 8, 9, 64, frames} {
				want := referenceMix(planes, terms, center, scale, enc.Kind == FloatPCM, n)
				got := make([]T, n)
				s.mix(got, terms)
				for i := range got {
					if !sameSample(got[i], want[i]) {
						t.Fatalf("%d terms %v, %d frames: sample %d is %v, want %v", count, terms, n, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func sameSample[T Sample](a, b T) bool {
	switch x := any(a).(type) {
	case float32:
		y := any(b).(float32)
		return math.Float32bits(x) == math.Float32bits(y) || x != x && y != y // NaN payloads may differ.
	case float64:
		y := any(b).(float64)
		return math.Float64bits(x) == math.Float64bits(y) || x != x && y != y
	}
	return a == b
}

func TestChannelMixKernelsMatchReference(t *testing.T) {
	special := []float64{0, math.Copysign(0, -1), 1, -1, math.NaN(), math.Inf(1), math.Inf(-1), 1e-40}
	t.Run("float32", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: FloatPCM, Bits: 32}, func(r *rand.Rand) float32 {
			if r.IntN(10) == 0 {
				return float32(special[r.IntN(len(special))])
			}
			return float32(r.Float64()*2 - 1)
		})
	})
	t.Run("float64", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: FloatPCM, Bits: 64}, func(r *rand.Rand) float64 {
			if r.IntN(10) == 0 {
				return special[r.IntN(len(special))]
			}
			return r.Float64()*2 - 1
		})
	})
	t.Run("int32", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: SignedPCM, Bits: 24}, func(r *rand.Rand) int32 {
			return int32(r.IntN(1<<24) - 1<<23)
		})
	})
	t.Run("int32 full scale", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: SignedPCM, Bits: 32}, func(r *rand.Rand) int32 {
			switch r.IntN(10) {
			case 0:
				return math.MaxInt32
			case 1:
				return math.MinInt32
			}
			return int32(r.Uint32())
		})
	})
	t.Run("int16", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: SignedPCM, Bits: 16}, func(r *rand.Rand) int16 {
			return int16(r.IntN(1<<16) - 1<<15)
		})
	})
	t.Run("uint8", func(t *testing.T) {
		checkMixKernels(t, Encoding{Kind: UnsignedPCM, Bits: 8}, func(r *rand.Rand) uint8 {
			return uint8(r.IntN(256))
		})
	})
}

// planeSource serves fixed planes in reads of at most chunk frames.
type planeSource[T Sample] struct {
	format Format
	planes Buffer[T]
	pos    int
	chunk  int
}

func (s *planeSource[T]) PCMFormat() Format { return s.format }

func (s *planeSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	n := min(dst.Frames(), s.chunk, len(s.planes[0])-s.pos)
	if n == 0 {
		return 0, io.EOF
	}
	for ch := range dst {
		copy(dst[ch], s.planes[ch][s.pos:s.pos+n])
	}
	s.pos += n
	return n, nil
}

func TestMapChannelsDirectRoutes(t *testing.T) {
	// Row 0 and row 4 read their channel without a copy. Channel 1 feeds two
	// rows, so row 1 copies it. Row 3 is silent.
	matrix := [][]float64{
		{1, 0, 0, 0},
		{0, 1, 0, 0},
		{0, 0.5, 0.5, 0},
		{0, 0, 0, 0},
		{0, 0, 0, 1},
	}
	const frames = 3000
	in := Format{RateHz: 48000, Layout: Layout{FrontLeft, FrontRight, BackLeft, BackRight}, Encoding: Encoding{Kind: SignedPCM, Bits: 16}}
	out := Layout{FrontLeft, FrontRight, FrontCenter, Subwoofer, BackCenter}
	planes := make(Buffer[int16], len(in.Layout))
	for ch := range planes {
		planes[ch] = make([]int16, frames)
		for i := range planes[ch] {
			planes[ch][i] = int16(i*(ch+3)%65536 - 32768)
		}
	}
	src, err := MapChannels(&planeSource[int16]{format: in, planes: planes, chunk: 700}, out, matrix)
	if err != nil {
		t.Fatal(err)
	}
	got := make(Buffer[int16], len(out))
	for ch := range got {
		got[ch] = make([]int16, 0, frames)
	}
	dst := make(Buffer[int16], len(out))
	for ch := range dst {
		dst[ch] = make([]int16, 1500)
	}
	for {
		n, err := src.ReadFrames(dst)
		for ch := range got {
			got[ch] = append(got[ch], dst[ch][:n]...)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for row, gains := range matrix {
		if len(got[row]) != frames {
			t.Fatalf("row %d has %d frames, want %d", row, len(got[row]), frames)
		}
		for i := range frames {
			var sum float64
			for col, g := range gains {
				if g != 0 {
					sum += float64(float64(planes[col][i]) * g)
				}
			}
			if want := int16(roundPCM(sum, 32768, 0)); got[row][i] != want {
				t.Fatalf("row %d frame %d is %d, want %d", row, i, got[row][i], want)
			}
		}
	}
}

func TestClampPCMMatchesRoundPCM(t *testing.T) {
	for _, bits := range []int{8, 16, 24, 32} {
		scale := math.Ldexp(1, bits-1)
		check := func(v float64) {
			if got, want := float64(clampPCM(v, scale)), roundPCM(v, scale, 0); got != want {
				t.Fatalf("%d bits: clampPCM(%v) is %v, want %v", bits, v, got, want)
			}
		}
		for _, k := range []float64{0, 1, 2, 3, 100, scale/2 + 0.5, scale - 2, scale - 1, scale, scale + 1, 1 << 52, 1 << 53} {
			for _, base := range []float64{k, k + 0.5, k - 0.5} {
				for _, sign := range []float64{1, -1} {
					v := sign * base
					check(v)
					check(math.Nextafter(v, math.Inf(1)))
					check(math.Nextafter(v, math.Inf(-1)))
				}
			}
		}
		for _, v := range []float64{0.49999999999999994, -0.49999999999999994, 1e-300, -1e-300, math.Copysign(0, -1), math.Inf(1), math.Inf(-1), math.MaxFloat64, -math.MaxFloat64} {
			check(v)
		}
		rng := rand.New(rand.NewPCG(3, uint64(bits)))
		for range 100000 {
			check((rng.Float64()*2 - 1) * scale * 1.1)
		}
	}
}
