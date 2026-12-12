package audio_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	flaccodec "github.com/BeatGlow/audio/media/codec/flac"
	"github.com/BeatGlow/audio/media/container/flac"
)

// Test sources: Smith, "Digital Audio Resampling Home Page" (CCRMA) for the
// bandlimited reconstruction the junction tests compare against; the sines are
// sampled at segment midpoints as the chain specification defines.

// sliceSource serves fixed planes in reads of at most chunk frames.
type sliceSource[T audio.Sample] struct {
	format audio.Format
	planes audio.Buffer[T]
	pos    int
	chunk  int
	err    error // returned instead of io.EOF at the end, when set
}

func (s *sliceSource[T]) PCMFormat() audio.Format { return s.format }

func (s *sliceSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	chunk := s.chunk
	if chunk == 0 {
		chunk = 1 << 30
	}
	n := min(dst.Frames(), chunk, len(s.planes[0])-s.pos)
	for ch := range dst {
		copy(dst[ch], s.planes[ch][s.pos:s.pos+n])
	}
	s.pos += n
	if s.pos == len(s.planes[0]) {
		if s.err != nil {
			return n, s.err
		}
		return n, io.EOF
	}
	return n, nil
}

func floatFormat(rate int) audio.Format {
	return audio.Format{RateHz: rate, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64}}
}

// sineSource returns frames of sin(2 pi f (start + (n+1/2)/rate) + phase).
func sineSource(rate int, freq, start float64, frames int) *sliceSource[float64] {
	plane := make([]float64, frames)
	for n := range plane {
		plane[n] = 0.5 * math.Sin(2*math.Pi*freq*(start+(float64(n)+0.5)/float64(rate)))
	}
	return &sliceSource[float64]{format: floatFormat(rate), planes: audio.Buffer[float64]{plane}, chunk: 700}
}

func constSource(rate, frames int, value float64) *sliceSource[float64] {
	plane := make([]float64, frames)
	for i := range plane {
		plane[i] = value
	}
	return &sliceSource[float64]{format: floatFormat(rate), planes: audio.Buffer[float64]{plane}, chunk: 500}
}

// drain reads src to EOF in blocks and returns the first channel.
func drain[T audio.Sample](t *testing.T, src audio.Source[T], block int) []T {
	t.Helper()
	buf := audio.NewBuffer[T](len(src.PCMFormat().Layout), block)
	var out []T
	for {
		n, err := src.ReadFrames(buf)
		out = append(out, buf[0][:n]...)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
	}
}

func newChain[T audio.Sample](t *testing.T, opts audio.ChainOptions[T], sources ...audio.Source[T]) *audio.Chain[T] {
	t.Helper()
	c, err := audio.NewChain(opts, sources...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func dB(x float64) float64 { return 20 * math.Log10(x/0.5) }

// junctionError returns the largest deviation of out from the reference sine
// within 20 ms of the junction frame.
func junctionError(out []float64, rate int, freq float64, junction int) float64 {
	w := rate / 50
	worst := 0.0
	for k := max(0, junction-w); k < min(len(out), junction+w); k++ {
		want := 0.5 * math.Sin(2*math.Pi*freq*(float64(k)+0.5)/float64(rate))
		worst = math.Max(worst, math.Abs(out[k]-want))
	}
	return worst
}

func TestChainSameRateHalvesEqualContinuous(t *testing.T) {
	// Two 44.1 kHz halves into 48 kHz use one kernel, so the result is one
	// continuous resampling.
	for _, freq := range []float64{997, 5000} {
		fixed := audio.ChainOptions[float64]{Format: floatFormat(48000)}
		whole := drain[float64](t, newChain(t, fixed, audio.Source[float64](sineSource(44100, freq, 0, 44100))), 256)
		halves := drain[float64](t, newChain(t, fixed,
			audio.Source[float64](sineSource(44100, freq, 0, 22050)),
			audio.Source[float64](sineSource(44100, freq, 0.5, 22050))), 333)
		if len(whole) != len(halves) {
			t.Fatalf("lengths %d and %d", len(whole), len(halves))
		}
		diff := 0.0
		for i := range whole {
			diff = math.Max(diff, math.Abs(whole[i]-halves[i]))
		}
		if diff == 0 {
			diff = 1e-30
		}
		t.Logf("%.0f Hz, 44.1 kHz halves vs whole: %.1f dB; junction vs sine: %.1f dB", freq,
			dB(diff), dB(junctionError(halves, 48000, freq, 24000)))
		if dB(diff) > -100 {
			t.Errorf("%.0f Hz: halves differ from continuous resampling by %.1f dB", freq, dB(diff))
		}
	}
}

func TestChainMixedRateJunction(t *testing.T) {
	for _, freq := range []float64{997, 5000} {
		c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)},
			audio.Source[float64](sineSource(44100, freq, 0, 22050)),
			audio.Source[float64](sineSource(48000, freq, 0.5, 24000)))
		out := drain[float64](t, c, 512)
		if len(out) != 48000 {
			t.Fatalf("got %d frames, want 48000", len(out))
		}
		e := dB(junctionError(out, 48000, freq, 24000))
		t.Logf("%.0f Hz, 44.1 kHz then 48 kHz: junction error %.1f dB", freq, e)
		if e > -40 {
			t.Errorf("%.0f Hz: junction error %.1f dB, want below -40 dB", freq, e)
		}
	}
	// And the reverse order, 48 kHz then 44.1 kHz.
	for _, freq := range []float64{997, 5000} {
		c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)},
			audio.Source[float64](sineSource(48000, freq, 0, 24000)),
			audio.Source[float64](sineSource(44100, freq, 0.5, 22050)))
		out := drain[float64](t, c, 512)
		e := dB(junctionError(out, 48000, freq, 24000))
		t.Logf("%.0f Hz, 48 kHz then 44.1 kHz: junction error %.1f dB", freq, e)
		if e > -40 {
			t.Errorf("%.0f Hz: junction error %.1f dB, want below -40 dB", freq, e)
		}
	}
}

// planeOf builds a mono source of the given values.
func planeOf[T audio.Sample](rate int, enc audio.Encoding, values []T) *sliceSource[T] {
	return &sliceSource[T]{
		format: audio.Format{RateHz: rate, Layout: audio.MonoLayout, Encoding: enc},
		planes: audio.Buffer[T]{values},
		chunk:  333,
	}
}

func checkBitExact[T audio.Sample](t *testing.T, enc audio.Encoding, gen func(r *rand.Rand) T) {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	values := make([]T, 7001)
	for i := range values {
		values[i] = gen(r)
	}
	for _, fixed := range []bool{false, true} {
		var opts audio.ChainOptions[T]
		if fixed {
			opts.Format = audio.Format{RateHz: 48000, Layout: audio.MonoLayout, Encoding: enc}
		}
		c := newChain(t, opts,
			audio.Source[T](planeOf(48000, enc, values[:3000])),
			audio.Source[T](planeOf(48000, enc, values[3000:3001])),
			audio.Source[T](planeOf(48000, enc, values[3001:])))
		got := drain[T](t, c, 257)
		if !slices.Equal(got, values) {
			t.Errorf("fixed=%v: concatenation differs from the input (%d frames, want %d)", fixed, len(got), len(values))
		}
	}
}

func TestChainBitExactConcatenation(t *testing.T) {
	// Equal-rate sources copy one for one: identity kernel, weight 1.
	t.Run("int16", func(t *testing.T) {
		checkBitExact(t, audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, func(r *rand.Rand) int16 {
			return int16(r.IntN(1<<16) - 1<<15)
		})
	})
	t.Run("int32 24-bit", func(t *testing.T) {
		checkBitExact(t, audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, func(r *rand.Rand) int32 {
			return int32(r.IntN(1<<24) - 1<<23)
		})
	})
	t.Run("float32", func(t *testing.T) {
		checkBitExact(t, audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, func(r *rand.Rand) float32 {
			return float32(r.NormFloat64())
		})
	})
	t.Run("uint8", func(t *testing.T) {
		checkBitExact(t, audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}, func(r *rand.Rand) uint8 {
			return uint8(r.IntN(256))
		})
	})
}

func TestChainBoundariesAndPosition(t *testing.T) {
	// Boundary frame is ceil(S*Ro - 1/2) of the source start time S. 1000
	// frames at 44.1 kHz end at 1088.43 output frames, and the following
	// 48 kHz source snaps to frame 1088.
	enc := audio.Encoding{Kind: audio.FloatPCM, Bits: 64}
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)},
		audio.Source[float64](constSource(44100, 1000, 0.25)))
	if err := c.Append(constSource(48000, 2000, 0.5), planeOf(48000, enc, make([]float64, 10))); err != nil {
		t.Fatal(err)
	}
	if c.Current() != -1 || c.Position() != 0 {
		t.Fatalf("before reading: current %d position %d", c.Current(), c.Position())
	}
	if got := c.TakeBoundaries(); !slices.Equal(got, []audio.ChainBoundary{{Index: 0, Frame: 0}}) {
		t.Fatalf("initial boundaries %v", got)
	}
	buf := audio.NewBuffer[float64](1, 500)
	if n, err := c.ReadFrames(buf); n != 500 || err != nil {
		t.Fatalf("read: %d, %v", n, err)
	}
	if c.Current() != 0 || c.Position() != 500 {
		t.Fatalf("current %d position %d", c.Current(), c.Position())
	}
	rest := drain[float64](t, c, 500)
	if want := 1088 + 2000 + 10; len(rest)+500 != want {
		t.Fatalf("total frames %d, want %d", len(rest)+500, want)
	}
	got := c.TakeBoundaries()
	want := []audio.ChainBoundary{{Index: 1, Frame: 1088}, {Index: 2, Frame: 3088}}
	if !slices.Equal(got, want) {
		t.Fatalf("boundaries %v, want %v", got, want)
	}
	if c.Current() != 2 || c.Position() != 3098 {
		t.Fatalf("at end: current %d position %d", c.Current(), c.Position())
	}
	if len(c.TakeBoundaries()) != 0 {
		t.Fatal("boundaries were not drained")
	}
}

func TestChainFollowFormatChange(t *testing.T) {
	enc := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	a := make([]int16, 1000)
	b := make([]int16, 700)
	for i := range a {
		a[i] = int16(i)
	}
	for i := range b {
		b[i] = int16(-i - 1)
	}
	c := newChain(t, audio.ChainOptions[int16]{},
		audio.Source[int16](planeOf(48000, enc, a)),
		audio.Source[int16](planeOf(48000, enc, a[:10])),
		audio.Source[int16](planeOf(44100, enc, b)))
	buf := audio.NewBuffer[int16](1, 400)
	var got []int16
	changes := 0
	for {
		n, err := c.ReadFrames(buf)
		got = append(got, buf[0][:n]...)
		if errors.Is(err, audio.ErrFormatChanged) {
			changes++
			if n != 0 {
				t.Fatalf("ErrFormatChanged came with %d frames", n)
			}
			if len(got) != 1010 {
				t.Fatalf("%d frames before the change, want 1010", len(got))
			}
			if rate := c.PCMFormat().RateHz; rate != 44100 {
				t.Fatalf("format after change: %d Hz", rate)
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if changes != 1 {
		t.Fatalf("%d format changes, want 1", changes)
	}
	want := append(append(slices.Clone(a), a[:10]...), b...)
	if !slices.Equal(got, want) {
		t.Fatal("frames differ across the format change")
	}
	bounds := c.TakeBoundaries()
	wantBounds := []audio.ChainBoundary{{0, 0}, {1, 1000}, {2, 1010}}
	if !slices.Equal(bounds, wantBounds) {
		t.Fatalf("boundaries %v, want %v", bounds, wantBounds)
	}
	if c.Position() != 1710 || c.Current() != 2 {
		t.Fatalf("position %d current %d", c.Position(), c.Current())
	}
}

func TestChainNext(t *testing.T) {
	calls := 0
	feed := []audio.Source[float64]{constSource(48000, 300, 1), constSource(48000, 200, 2)}
	opts := audio.ChainOptions[float64]{
		Format: floatFormat(48000),
		Next: func() (audio.Source[float64], error) {
			calls++
			if len(feed) == 0 {
				return nil, nil
			}
			s := feed[0]
			feed = feed[1:]
			return s, nil
		},
	}
	// Next is not called while sources are queued.
	c := newChain(t, opts, audio.Source[float64](constSource(48000, 100, 0)))
	got := drain[float64](t, c, 64)
	if len(got) != 600 || calls != 3 {
		t.Fatalf("%d frames and %d calls of Next, want 600 and 3", len(got), calls)
	}
	if got[99] != 0 || got[100] != 1 || got[399] != 1 || got[400] != 2 {
		t.Fatalf("values around the cuts: %v %v %v %v", got[99], got[100], got[399], got[400])
	}
	if err := c.Append(constSource(48000, 1, 0)); err == nil {
		t.Fatal("Append after the end succeeded")
	}
	// An error from Next is returned, and the next read calls Next again.
	boom := errors.New("boom")
	fail := true
	c = newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000), Next: func() (audio.Source[float64], error) {
		if fail {
			fail = false
			return nil, boom
		}
		return nil, nil
	}}, audio.Source[float64](constSource(48000, 10, 1)))
	buf := audio.NewBuffer[float64](1, 64)
	n, err := c.ReadFrames(buf)
	if !errors.Is(err, boom) {
		t.Fatalf("got %d, %v", n, err)
	}
	more := drain[float64](t, c, 64)
	if n+len(more) != 10 {
		t.Fatalf("%d frames after the error, want 10 in all", n+len(more))
	}
}

func TestChainEOFSticky(t *testing.T) {
	c := newChain(t, audio.ChainOptions[float64]{}, audio.Source[float64](constSource(48000, 10, 1)))
	buf := audio.NewBuffer[float64](1, 64)
	n, err := c.ReadFrames(buf)
	if n != 10 || !errors.Is(err, io.EOF) {
		t.Fatalf("got %d, %v", n, err)
	}
	for range 3 {
		if n, err := c.ReadFrames(buf); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("after EOF: %d, %v", n, err)
		}
	}
	if err := c.Append(constSource(48000, 10, 1)); err == nil {
		t.Fatal("Append after EOF succeeded")
	}
}

func TestChainSourceError(t *testing.T) {
	boom := errors.New("boom")
	src := constSource(48000, 5000, 1)
	src.err = boom
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)}, audio.Source[float64](src))
	buf := audio.NewBuffer[float64](1, 8000)
	n, err := c.ReadFrames(buf)
	if !errors.Is(err, boom) || n == 0 || n > 5000 {
		t.Fatalf("got %d, %v", n, err)
	}
	if _, err := c.ReadFrames(buf); !errors.Is(err, boom) {
		t.Fatalf("second read: %v, want the source error again", err)
	}
	src.err = nil
	src.pos = len(src.planes[0])
	rest := drain[float64](t, c, 8000)
	if n+len(rest) != 5000 {
		t.Fatalf("%d frames in all, want 5000", n+len(rest))
	}
}

func TestChainAppendConcurrent(t *testing.T) {
	const sources, frames = 60, 150
	done := make(chan struct{})
	c := newChain(t, audio.ChainOptions[float64]{
		Format: floatFormat(48000),
		Next: func() (audio.Source[float64], error) {
			<-done
			return nil, nil
		},
	}, audio.Source[float64](constSource(48000, frames, 0)))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 1; i <= sources; i++ {
			if err := c.Append(constSource(48000, frames, float64(i))); err != nil {
				t.Error(err)
			}
		}
		close(done)
	}()
	stop := make(chan struct{})
	var bounds []audio.ChainBoundary
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				bounds = append(bounds, c.TakeBoundaries()...)
				return
			default:
				_ = c.Position()
				_ = c.Current()
				bounds = append(bounds, c.TakeBoundaries()...)
			}
		}
	}()
	got := drain[float64](t, c, 100)
	close(stop)
	wg.Wait()
	if len(got) != (sources+1)*frames {
		t.Fatalf("%d frames, want %d", len(got), (sources+1)*frames)
	}
	for i, v := range got {
		if v != float64(i/frames) {
			t.Fatalf("frame %d is %v, want %d", i, v, i/frames)
		}
	}
	if len(bounds) != sources+1 || bounds[sources].Frame != int64(sources*frames) {
		t.Fatalf("%d boundaries, last %v", len(bounds), bounds[len(bounds)-1])
	}
}

func TestChainConvertsToFixedFormat(t *testing.T) {
	// 16-bit codes in an int32 source become 24-bit codes, times 256.
	in := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	out := audio.Encoding{Kind: audio.SignedPCM, Bits: 24}
	c := newChain(t, audio.ChainOptions[int32]{Format: audio.Format{RateHz: 48000, Layout: audio.MonoLayout, Encoding: out}},
		audio.Source[int32](planeOf(48000, in, []int32{1, -2, 3})), audio.Source[int32](planeOf(48000, out, []int32{5, 6})))
	got := drain[int32](t, c, 16)
	if want := []int32{256, -512, 768, 5, 6}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestChainValidation(t *testing.T) {
	good := audio.Source[float64](constSource(48000, 10, 0))
	if _, err := audio.NewChain(audio.ChainOptions[float64]{CrossfadeFrames: -1}, good); err == nil {
		t.Error("negative crossfade accepted")
	}
	if _, err := audio.NewChain(audio.ChainOptions[float64]{}, nil); err == nil {
		t.Error("nil source accepted")
	}
	if _, err := audio.NewChain(audio.ChainOptions[float64]{}); err == nil {
		t.Error("following chain without a source accepted")
	}
	bad := constSource(48000, 10, 0)
	bad.format.RateHz = 0
	if _, err := audio.NewChain(audio.ChainOptions[float64]{}, audio.Source[float64](bad)); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("invalid source format: %v", err)
	}
	slow := constSource(4000, 10, 0)
	if _, err := audio.NewChain(audio.ChainOptions[float64]{Format: floatFormat(48000)}, audio.Source[float64](slow)); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("4 kHz source into 48 kHz: %v", err)
	}
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)}, good)
	if err := c.Append(nil); err == nil {
		t.Error("Append(nil) succeeded")
	}
	if _, err := c.ReadFrames(audio.NewBuffer[float64](2, 8)); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong channel count: %v", err)
	}
	if n, err := c.ReadFrames(audio.NewBuffer[float64](1, 0)); n != 0 || err != nil {
		t.Errorf("empty buffer: %d, %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ReadFramesContext(ctx, audio.NewBuffer[float64](1, 8)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read: %v", err)
	}
	if _, err := c.ReadFramesContext(nil, audio.NewBuffer[float64](1, 8)); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // nil context is the case under test
		t.Errorf("nil context: %v", err)
	}
	if got := drain[float64](t, c, 8); len(got) != 10 {
		t.Errorf("read after cancellation delivered %d frames, want 10", len(got))
	}
}

func TestChainFLACHalves(t *testing.T) {
	// Two FLAC files encoded by this repository and decoded through
	// media.NewReader join bit-exactly.
	ctx := context.Background()
	pcm := audio.Format{RateHz: 48000, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	r := rand.New(rand.NewPCG(3, 4))
	values := make([]int32, 20000)
	for i := range values {
		values[i] = int32(8000*math.Sin(float64(i)*0.05)) + int32(r.IntN(200)-100)
	}
	encode := func(part []int32) []byte {
		var buf bytes.Buffer
		w, err := media.NewWriter[int32](ctx, &buf, flac.Container{}, flaccodec.Codec{}, pcm)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteFrames(audio.Buffer[int32]{part}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	open := func(data []byte) audio.Source[int32] {
		rd, err := media.NewReader[int32](ctx, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rd.Close() })
		return rd
	}
	c := newChain(t, audio.ChainOptions[int32]{Format: pcm},
		open(encode(values[:7777])), open(encode(values[7777:])))
	got := drain[int32](t, c, 1000)
	if !slices.Equal(got, values) {
		t.Fatalf("decoded halves differ: %d frames, want %d", len(got), len(values))
	}
}

func TestChainFLACMixedRateHalves(t *testing.T) {
	// The halves of one 997 Hz sine, 0.5 s at 44.1 kHz then 0.5 s at 48 kHz,
	// as 24-bit FLAC files decoded through media.NewReader, played through a
	// chain fixed at 48 kHz. The junction bound is that of
	// TestChainMixedRateJunction; 24-bit quantization is far below it.
	ctx := context.Background()
	const freq = 997.0
	encode := func(rate, frames int, start float64) []byte {
		pcm := audio.Format{RateHz: rate, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
		part := make([]int32, frames)
		for n := range part {
			part[n] = int32(math.Round(0.5 * (1 << 23) * math.Sin(2*math.Pi*freq*(start+(float64(n)+0.5)/float64(rate)))))
		}
		var buf bytes.Buffer
		w, err := media.NewWriter[int32](ctx, &buf, flac.Container{}, flaccodec.Codec{}, pcm)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteFrames(audio.Buffer[int32]{part}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	open := func(data []byte) audio.Source[float64] {
		rd, err := media.NewReader[float64](ctx, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rd.Close() })
		return rd
	}
	c := newChain(t, audio.ChainOptions[float64]{Format: floatFormat(48000)},
		open(encode(44100, 22050, 0)), open(encode(48000, 24000, 0.5)))
	out := drain[float64](t, c, 1000)
	if len(out) != 48000 {
		t.Fatalf("got %d frames, want 48000", len(out))
	}
	e := dB(junctionError(out, 48000, freq, 24000))
	t.Logf("FLAC 44.1 kHz then 48 kHz: junction error %.1f dB", e)
	if e > -40 {
		t.Errorf("junction error %.1f dB, want below -40 dB", e)
	}
}
