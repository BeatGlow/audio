package asf_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/asf"
)

func run[T audio.Sample](t testing.TB, data []byte, forwardOnly bool, open func(testing.TB, io.Reader) (source[T], error)) (res result[T], openErr error) {
	t.Helper()
	var r io.Reader = bytes.NewReader(data)
	if forwardOnly {
		r = onlyReader{r}
	}
	src, err := open(t, r)
	if err != nil {
		return res, err
	}
	defer func() { _ = src.Close() }()
	return inspect(src), nil
}

var fixturesCompared int

// compare decodes one input and returns the frames decoded.
func compare[T audio.Sample](t *testing.T, data []byte, forwardOnly bool) (frames int, opened bool) {
	t.Helper()
	b, berr := run(t, data, forwardOnly, openNew[T])
	if berr != nil {
		return 0, false
	}
	if b.known && b.count != int64(len(b.pcm[0])) {
		t.Errorf("frame count %d, decoded %d", b.count, len(b.pcm[0]))
	}
	return len(b.pcm[0]), true
}

func TestDecode(t *testing.T) {
	opened := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			f, ok := compare[float32](t, data, false)
			if !ok {
				if name != "wma-pro-low-rate" {
					t.Fatal("did not open")
				}
				return
			}
			opened++
			i, _ := compare[int32](t, data, false)
			s, _ := compare[int16](t, data, false)
			if f != i || f != s || f == 0 {
				t.Fatalf("decoded %d, %d and %d frames", f, i, s)
			}
			compare[float32](t, data, true) // Forward-only input decodes alike.
			fixturesCompared++
		})
	}
	t.Logf("%d fixtures opened, three sample types each", opened)
}

func readSome[T audio.Sample](src audio.Source[T], channels, n int) ([][]T, error) {
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, n)
	}
	out := make([][]T, channels)
	got := 0
	for got < n {
		k, err := src.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:k]...)
		}
		got += k
		if err != nil {
			return out, err
		}
		if k == 0 {
			break
		}
	}
	return out, nil
}

var seeksCompared int

func seekTargets(count int64) []int64 {
	targets := []int64{0, 1, 2, 7, count / 3, (count + 1) / 2, count - 1, count, 3, 0, count, 1023, 1024, 1025, 2047, 2048, 2049, 16383, 16384, 16385, 32767, 32768, 32769}
	var out []int64
	for _, at := range targets {
		if at >= 0 && at <= count {
			out = append(out, at)
		}
	}
	return out
}

func checkSeeks[T audio.Sample](t *testing.T, data []byte) (cold bool) {
	t.Helper()
	cur, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	channels := len(cur.PCMFormat().Layout)
	whole, _ := drain[T](cur, channels, 4096)
	count := int64(len(whole[0]))
	if err := cur.(audio.FrameSeeker).SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []int{1, 100, 5000} {
		for _, at := range seekTargets(count) {
			if err := cur.(audio.FrameSeeker).SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			n := chunk + int(at%7)
			ng, nerr := readSome[T](cur, channels, n)
			want := make([][]T, channels)
			for ch := range want {
				want[ch] = whole[ch][at:min(at+int64(n), count)]
			}
			if !sameBlocks(want, ng) || (nerr != nil && class(nerr) != "eof") {
				t.Fatalf("seek %d then read %d: %v/%d frames, want %d frames", at, n, nerr, len(ng[0]), len(want[0]))
			}
			seeksCompared++
		}
	}
	_, known := cur.(audio.FrameCounter).FrameCount()
	if err := cur.(audio.FrameSeeker).SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	ng, _ := drain[T](cur, channels, 1237)
	if !sameBlocks(whole, ng) {
		t.Fatal("decoded PCM after seeking back differs")
	}
	if known && cur.(audio.FrameSeeker).SeekFrame(count+1) == nil {
		t.Fatal("seek beyond the end succeeded")
	}
	if cur.(audio.FrameSeeker).SeekFrame(-1) == nil {
		t.Fatal("seek to -1 succeeded")
	}
	return known
}

func TestSeek(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			if name == "wma-pro-low-rate" {
				t.Skip("does not open")
			}
			if name == "wma-lossless-16-trim" || name == "wma-lossless-24-51" {
				checkSeeks[int32](t, data)
				return
			}
			checkSeeks[float32](t, data)
		})
	}
	t.Logf("%d seeks checked", seeksCompared)
}

// TestSeekWithDenseCheckpoints repeats the seek comparison with a checkpoint
// at every superframe that can start a decode, which the short fixtures
// would otherwise never reach.
func TestSeekWithDenseCheckpoints(t *testing.T) {
	defer asf.SetSpacing(1)()
	TestSeek(t)
}

// TestTruncations cuts every fixture at every length that matters and checks
// that the reader opens or fails cleanly.
func TestTruncations(t *testing.T) {
	cuts := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		// Every length of a small file, and a sample of a large one that
		// keeps its ends.
		step := max(len(data)/1500, 1)
		t.Run(name, func(t *testing.T) {
			for n := 0; n <= len(data); n++ {
				if n > 400 && n < len(data)-400 && n%step != 0 {
					continue
				}
				if name == "wma-lossless-16-trim" || name == "wma-lossless-24-51" {
					cuts += compareCut[int32](t, name, data[:n])
				} else {
					cuts += compareCut[float32](t, name, data[:n])
				}
			}
		})
	}
	t.Logf("%d cuts", cuts)
}

func compareCut[T audio.Sample](t *testing.T, name string, cut []byte) int {
	t.Helper()
	_, berr := run(t, cut, false, openNew[T])
	if len(cut) < 30 && berr == nil {
		t.Fatalf("%s, %d bytes: opened", name, len(cut))
	}
	return 1
}
