package ape_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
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

// compare decodes one input and checks its frame count against the PCM. It
// returns the frames decoded.
func compare[T audio.Sample](t *testing.T, data []byte, forwardOnly bool) (frames int, opened bool) {
	t.Helper()
	b, berr := run(t, data, forwardOnly, openNew[T])
	if berr != nil {
		return 0, false
	}
	if !b.known || !b.seekable {
		t.Errorf("frame count %d/%v, seekable %v", b.count, b.known, b.seekable)
	}
	if b.count != int64(len(b.pcm[0])) {
		t.Errorf("frame count %d, decoded %d", b.count, len(b.pcm[0]))
	}
	return len(b.pcm[0]), true
}

var fixturesCompared, seeksCompared int

func TestDecode(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			n, ok := compare[int32](t, data, false)
			if !ok || n == 0 {
				t.Fatal("did not open")
			}
			f, _ := compare[float32](t, data, false)
			s, _ := compare[int16](t, data, false)
			if n != f || n != s {
				t.Fatalf("decoded %d, %d and %d frames", n, f, s)
			}
			if _, ok := compare[int32](t, data, true); ok {
				t.Fatal("a forward-only input opened")
			}
			fixturesCompared++
		})
	}
	t.Logf("%d fixtures, three sample types each", fixturesCompared)
}

// target frames for seeks: block edges, the final frame and the end.
func seekTargets(count, frameBlocks, finalBlocks int64) []int64 {
	last := count - finalBlocks
	targets := []int64{0, 1, 2, 7, count / 3, (count + 1) / 2, count - 1, count, 3, 0, count}
	for _, edge := range []int64{frameBlocks, 2 * frameBlocks, last} {
		for d := int64(-2); d <= 2; d++ {
			targets = append(targets, edge+d)
		}
	}
	var out []int64
	for _, at := range targets {
		if at >= 0 && at <= count {
			out = append(out, at)
		}
	}
	return out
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

func checkSeeksData(t *testing.T, name string, data []byte) {
	t.Helper()
	if strings.Contains(name, "float") {
		checkSeeks[float32](t, data)
		return
	}
	checkSeeks[int32](t, data)
}

func checkSeeks[T audio.Sample](t *testing.T, data []byte) {
	t.Helper()
	whole, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	channels := len(whole.PCMFormat().Layout)
	ref, _ := drain[T](whole, channels, 1237)
	_ = whole.Close()
	cur, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	count, _ := any(cur).(audio.FrameCounter).FrameCount()
	if count != int64(len(ref[0])) {
		t.Fatalf("frame count %d, decoded %d", count, len(ref[0]))
	}
	h, err := ape.Read(bytes.NewReader(data[len(data)-plainSize(t, data):]), int64(plainSize(t, data)))
	if err != nil {
		t.Fatal(err)
	}
	frameBlocks, finalBlocks := h.FrameBlocks, h.FinalBlocks
	for _, chunk := range []int{1, 100} {
		for _, at := range seekTargets(count, frameBlocks, finalBlocks) {
			if err := cur.(audio.FrameSeeker).SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			n := chunk + int(at%7)
			ng, nerr := readSome[T](cur, channels, n)
			want := make([][]T, channels)
			for ch := range want {
				want[ch] = ref[ch][at:min(at+int64(n), count)]
			}
			if !sameBlocks(ng, want) {
				t.Fatalf("seek %d then read: %d frames, %v; want %d frames", at, len(ng[0]), nerr, len(want[0]))
			}
			seeksCompared++
		}
	}
	for _, bad := range []int64{count + 1, -1} {
		if cur.(audio.FrameSeeker).SeekFrame(bad) == nil {
			t.Fatalf("seek to %d succeeded", bad)
		}
	}
	// A seek after a failed one still works.
	if err := cur.(audio.FrameSeeker).SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	ng, _ := drain[T](cur, channels, 1237)
	if !sameBlocks(ref, ng) {
		t.Fatal("decoded PCM after seeking back differs")
	}
}

func TestSeek(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "float") {
				checkSeeks[float32](t, data)
				return
			}
			checkSeeks[int32](t, data)
		})
	}
	t.Logf("%d seeks checked", seeksCompared)
}

// goldenLine returns a line of a golden record, or false.
func goldenLine(t *testing.T, name, key string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile("../../../internal/test/golden/testdata/golden/fixtures/testdata__ape__" + name + ".b64.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, key+" = "); ok {
			return v, true
		}
	}
	return "", false
}

func mustGolden(t *testing.T, name, key string) string {
	t.Helper()
	v, ok := goldenLine(t, name, key)
	if !ok {
		t.Fatalf("golden record of %s has no %s", name, key)
	}
	return v
}

// digest hashes planes as the golden records do: interleaved little-endian
// 32-bit words, or float bits.
func digest[T audio.Sample](pcm [][]T) string {
	h := sha256.New()
	var b [4]byte
	for i := range pcm[0] {
		for _, plane := range pcm {
			switch v := any(plane[i]).(type) {
			case int32:
				binary.LittleEndian.PutUint32(b[:], uint32(v))
			case float32:
				binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
			}
			_, _ = h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

var summaryPattern = regexp.MustCompile(`frames=(\d+) end=(\S+) sha256=([0-9a-f]+)`)
var seekPattern = regexp.MustCompile(`frame=(-?\d+) error=(\S+)`)

func formatLine[T audio.Sample](f audio.Format) string {
	var names []string
	for _, c := range f.Layout {
		names = append(names, fmt.Sprint(c))
	}
	kind := "signed"
	if f.Encoding.Kind == audio.FloatPCM {
		kind = "float"
	}
	return fmt.Sprintf("rate=%d channels=%d layout=%s encoding=%s%d", f.RateHz, len(f.Layout), strings.Join(names, ","), kind, f.Encoding.Bits)
}

// TestGoldenRecords replays the golden records of every fixture
// through the new path: format, frame count, PCM digest, seeks and the cut
// files.
func TestGoldenRecords(t *testing.T) {
	cuts := map[string]func(int) int{
		"quarter":     func(n int) int { return n / 4 },
		"half":        func(n int) int { return n / 2 },
		"nine-tenths": func(n int) int { return n * 9 / 10 },
		"minus-one":   func(n int) int { return n - 1 },
		"16":          func(int) int { return 16 },
		"64":          func(int) int { return 64 },
	}
	records := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		if strings.Contains(name, "float") {
			goldenFixture[float32](t, name, data, cuts, &records)
		} else {
			goldenFixture[int32](t, name, data, cuts, &records)
		}
	}
	t.Logf("%d golden lines checked", records)
}

func goldenFixture[T audio.Sample](t *testing.T, name string, data []byte, cuts map[string]func(int) int, lines *int) {
	t.Run(name, func(t *testing.T) {
		check := func(key, got string) {
			t.Helper()
			*lines++
			if want := mustGolden(t, name, key); got != want {
				t.Errorf("%s = %q, golden %q", key, got, want)
			}
		}
		src, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = src.Close() }()
		check("open.format", formatLine[T](src.PCMFormat()))
		count, known := src.(audio.FrameCounter).FrameCount()
		check("open.frame-count", fmt.Sprint(count))
		check("open.can-seek", fmt.Sprint(known))
		pcm, end := drain[T](src, len(src.PCMFormat().Layout), 777)
		check("decode.frames", fmt.Sprint(len(pcm[0])))
		check("decode.end", class(end))
		check("decode.sha256", digest(pcm))
		if count != int64(len(pcm[0])) {
			t.Errorf("frame count %d, decoded %d", count, len(pcm[0]))
		}

		// Every recorded seek, then the tail it leaves.
		for _, key := range []string{"start", "one", "third", "middle", "last", "end", "recover"} {
			m := seekPattern.FindStringSubmatch(mustGolden(t, name, "seek."+key))
			if m == nil || m[2] != "ok" {
				t.Fatalf("seek.%s: record %q", key, mustGolden(t, name, "seek."+key))
			}
			at, _ := strconv.ParseInt(m[1], 10, 64)
			if err := src.(audio.FrameSeeker).SeekFrame(at); err != nil {
				t.Fatalf("seek %s (%d): %v", key, at, err)
			}
			tail, end := drain[T](src, len(src.PCMFormat().Layout), 1237)
			check("seek."+key+".tail.frames", fmt.Sprint(len(tail[0])))
			check("seek."+key+".tail.end", class(end))
			if len(tail[0]) == 0 {
				check("seek."+key+".tail.sha256", hex.EncodeToString(sha256.New().Sum(nil)))
			} else {
				check("seek."+key+".tail.sha256", digest(tail))
			}
		}
		for _, bad := range []struct {
			key string
			at  int64
		}{{"past-end", count + 1}, {"negative", -1}} {
			*lines++
			if err := src.(audio.FrameSeeker).SeekFrame(bad.at); err == nil {
				t.Errorf("seek.%s succeeded", bad.key)
			}
		}

		if v, ok := goldenLine(t, name, "forward.error"); ok {
			_, err := media.NewReader[T](t.Context(), onlyReader{bytes.NewReader(data)})
			check("forward.error", class(err))
			_ = v
		}
		_, err = media.NewReader[T](t.Context(), bytes.NewReader(data), media.WithTrack(1))
		check("option.track-1", "open-error="+class(err))

		for cut, size := range cuts {
			line, ok := goldenLine(t, name, "truncated."+cut+".open")
			if !ok {
				continue // The record has no cut this small file lacks.
			}
			got := data[:size(len(data))]
			res, rerr := run(t, got, false, openNew[T])
			*lines++
			if rest, ok := strings.CutPrefix(line, "open-error="); ok {
				if rerr == nil || class(rerr) != rest {
					t.Errorf("truncated.%s: error %v, golden %s", cut, rerr, rest)
				}
				continue
			}
			m := summaryPattern.FindStringSubmatch(line)
			if rerr != nil || m == nil {
				t.Errorf("truncated.%s: error %v, golden %q", cut, rerr, line)
				continue
			}
			if m[1] != fmt.Sprint(len(res.pcm[0])) || m[2] != class(res.end) || digest(res.pcm) != m[3] {
				t.Errorf("truncated.%s: %d frames %s, golden %s frames %s", cut, len(res.pcm[0]), class(res.end), m[1], m[2])
			}
		}
	})
}

// TestTruncations cuts every fixture at every length that matters. A cut
// that opens must decode a prefix of the whole file's PCM.
func TestTruncations(t *testing.T) {
	cutsTried := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		// Every length of a small file, and a sample of a large one that
		// keeps its ends.
		step := max(len(data)/1500, 1)
		kind := func(t *testing.T) {
			whole32, _ := run(t, data, false, openNew[int32])
			wholeF, _ := run(t, data, false, openNew[float32])
			for n := 0; n <= len(data); n++ {
				if n > 200 && n < len(data)-200 && n%step != 0 {
					continue
				}
				cut := data[:n]
				if strings.Contains(name, "float") {
					cutsTried += compareCut(t, name, cut, wholeF.pcm)
				} else {
					cutsTried += compareCut(t, name, cut, whole32.pcm)
				}
			}
		}
		t.Run(name, kind)
	}
	t.Logf("%d cuts", cutsTried)
}

func compareCut[T audio.Sample](t *testing.T, name string, cut []byte, whole [][]T) int {
	t.Helper()
	b, berr := run(t, cut, false, openNew[T])
	if berr != nil {
		return 1
	}
	if len(b.pcm[0]) > len(whole[0]) {
		t.Fatalf("%s, %d bytes: %d frames, the whole file has %d", name, len(cut), len(b.pcm[0]), len(whole[0]))
	}
	prefix := make([][]T, len(whole))
	for ch := range prefix {
		prefix[ch] = whole[ch][:len(b.pcm[0])]
	}
	// A cut inside the last frame of the oldest archive format decodes the
	// missing words as zeros, so only its length is checked.
	if !strings.HasPrefix(name, "archive2100") && !sameBlocks(b.pcm, prefix) {
		t.Fatalf("%s, %d bytes: PCM is not a prefix of the whole file (%v)", name, len(cut), b.end)
	}
	return 1
}

// plainSize is the size of the APE file in data, which may start with an ID3
// tag.
func plainSize(t testing.TB, data []byte) int {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("ID3")) {
		return len(data)
	}
	n := 10 + (int(data[6])<<21 | int(data[7])<<14 | int(data[8])<<7 | int(data[9]))
	return len(data) - n
}
