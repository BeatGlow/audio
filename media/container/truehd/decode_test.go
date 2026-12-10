package truehd_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/truehd"
)

// compare checks that a seekable and a forward-only input give the same
// result. It returns the frames decoded and whether the input opened.
func compare[T audio.Sample](t *testing.T, data []byte, forwardOnly bool) (frames int, opened bool) {
	t.Helper()
	a := run[T](t, data, false)
	b := run[T](t, data, forwardOnly)
	if (a.openErr == nil) != (b.openErr == nil) {
		t.Fatalf("open: seekable error %v, other error %v", a.openErr, b.openErr)
	}
	if a.openErr != nil {
		return 0, false
	}
	if !a.format.Equal(b.format) {
		t.Errorf("format: %+v, %+v", a.format, b.format)
	}
	if a.count != b.count || a.known != b.known {
		t.Errorf("frame count: %d/%v, %d/%v", a.count, a.known, b.count, b.known)
	}
	if !sameBlocks(a.pcm, b.pcm) {
		t.Errorf("PCM differs: %d frames, %d frames", len(a.pcm[0]), len(b.pcm[0]))
	}
	if class(a.end) != class(b.end) {
		t.Errorf("end: seekable %v, other %v", a.end, b.end)
	}
	return len(a.pcm[0]), true
}

func TestDecodeModesAgree(t *testing.T) {
	total := 0
	for _, f := range fixtures(t) {
		for _, forward := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forward=%v", f.name, forward), func(t *testing.T) {
				n, ok := compare[int32](t, f.data, forward)
				if !ok || n == 0 {
					t.Fatal("did not open")
				}
				m, _ := compare[float32](t, f.data, forward)
				k, _ := compare[int16](t, f.data, forward)
				if n != m || n != k {
					t.Fatalf("decoded %d, %d and %d frames", n, m, k)
				}
				total++
			})
		}
	}
	t.Logf("%d fixture and mode combinations, three sample types each", total)
}

// goldenLine returns a line of a golden record.
func goldenLine(t *testing.T, name, key string) string {
	t.Helper()
	data := readFile(t, "../../../internal/test/golden/testdata/golden/fixtures/internal__truehd__testdata__"+name+".txt")
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, key+" = "); ok {
			return v
		}
	}
	t.Fatalf("golden record of %s has no %s", name, key)
	return ""
}

var summaryPattern = regexp.MustCompile(`frames=(\d+) end=(\S+) sha256=([0-9a-f]+)`)

// digest hashes planes as the golden records do: interleaved little-endian
// 32-bit integers.
func digest(pcm [][]int32) string {
	h := sha256.New()
	var b [4]byte
	for i := range pcm[0] {
		for _, plane := range pcm {
			binary.LittleEndian.PutUint32(b[:], uint32(plane[i]))
			_, _ = h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestGoldenRecords replays the golden records of the raw fixtures
// through the new path, including the truncated inputs.
func TestGoldenRecords(t *testing.T) {
	cuts := map[string]func(int) int{
		"quarter":     func(n int) int { return n / 4 },
		"half":        func(n int) int { return n / 2 },
		"nine-tenths": func(n int) int { return n * 9 / 10 },
		"minus-one":   func(n int) int { return n - 1 },
		"0":           func(int) int { return 0 },
		"1":           func(int) int { return 1 },
		"4":           func(int) int { return 4 },
		"16":          func(int) int { return 16 },
		"64":          func(int) int { return 64 },
	}
	checked := 0
	for _, f := range fixtures(t) {
		if !f.golden {
			continue
		}
		t.Run(f.name, func(t *testing.T) {
			full := run[int32](t, f.data, false)
			if full.openErr != nil {
				t.Fatal(full.openErr)
			}
			if got := goldenLine(t, f.name, "decode.frames"); got != fmt.Sprint(len(full.pcm[0])) || goldenLine(t, f.name, "decode.end") != class(full.end) {
				t.Fatalf("frames %d end %v, golden %s", len(full.pcm[0]), full.end, got)
			}
			if got := digest(full.pcm); got != goldenLine(t, f.name, "decode.sha256") {
				t.Errorf("decode digest %s differs from the golden record", got)
			}
			var names []string
			for _, c := range full.format.Layout {
				names = append(names, fmt.Sprint(c))
			}
			want := fmt.Sprintf("rate=%d channels=%d layout=%s encoding=signed24", full.format.RateHz, len(full.format.Layout), strings.Join(names, ","))
			if got := goldenLine(t, f.name, "open.format"); got != want {
				t.Errorf("format %q, golden %q", want, got)
			}
			if goldenLine(t, f.name, "open.can-seek") != "false" || full.seekable {
				t.Errorf("seekable %v", full.seekable)
			}
			if goldenLine(t, f.name, "open.frame-count") != "unavailable" || full.count != 0 || full.known {
				t.Errorf("frame count %d/%v", full.count, full.known)
			}
			for name, cut := range cuts {
				line := goldenLine(t, f.name, "truncated."+name+".open")
				data := f.data[:cut(len(f.data))]
				got := run[int32](t, data, false)
				if rest, ok := strings.CutPrefix(line, "open-error="); ok {
					// The media reader decides the error for inputs shorter
					// than the probe window; the record is compared
					// with it where the container decides.
					if got.openErr == nil {
						t.Errorf("truncated.%s: opened, golden %s", name, rest)
					} else if len(data) >= truehd.StreamPrefixSize && class(got.openErr) != rest {
						t.Errorf("truncated.%s: error %v, golden %s", name, got.openErr, rest)
					}
					checked++
					continue
				}
				m := summaryPattern.FindStringSubmatch(line)
				if got.openErr != nil || m == nil {
					t.Errorf("truncated.%s: error %v, golden %q", name, got.openErr, line)
					continue
				}
				if m[1] != fmt.Sprint(len(got.pcm[0])) || m[2] != class(got.end) || digest(got.pcm) != m[3] {
					t.Errorf("truncated.%s: %d frames %s, golden %s frames %s", name, len(got.pcm[0]), class(got.end), m[1], m[2])
				}
				checked++
			}
		})
	}
	t.Logf("%d truncation records", checked)
}

// TestTruncationsMatchLegacy cuts every fixture at every length that
// matters: all of them near the start and around each access unit boundary,
// and a sample of the rest.
func TestTruncationsMatchLegacy(t *testing.T) {
	cuts := 0
	for _, f := range fixtures(t) {
		if strings.HasPrefix(f.name, "timestamp-") && f.name != "timestamp-48000-51.thd" && f.name != "timestamp-96000-stereo.thd" {
			continue
		}
		boundary := map[int]bool{}
		off, _ := truehd.StreamOffset(f.data[:truehd.StreamPrefixSize])
		boundary[off] = true
		for _, u := range units(t, f.data) {
			for d := -5; d <= 5; d++ {
				boundary[off+d] = true
			}
			off += len(u)
		}
		for n := 0; n <= len(f.data); n++ {
			if n > 120 && n%53 != 0 && !boundary[n] && n != len(f.data)-1 {
				continue
			}
			cut := f.data[:n]
			a := run[int32](t, cut, false)
			b := run[int32](t, cut, n%2 == 0)
			cuts++
			if n < truehd.StreamPrefixSize {
				// The media reader decides short inputs before the container
				// sees them; both must fail.
				if a.openErr == nil || b.openErr == nil {
					t.Fatalf("%s, %d bytes: seekable %v, other %v", f.name, n, a.openErr, b.openErr)
				}
				continue
			}
			if (a.openErr == nil) != (b.openErr == nil) || a.openErr != nil && class(a.openErr) != class(b.openErr) {
				t.Fatalf("%s, %d bytes: seekable %v, other %v", f.name, n, a.openErr, b.openErr)
			}
			if a.openErr != nil {
				continue
			}
			if !sameBlocks(a.pcm, b.pcm) || class(a.end) != class(b.end) {
				t.Fatalf("%s, %d bytes: seekable %d frames (%v), other %d frames (%v)",
					f.name, n, len(a.pcm[0]), a.end, len(b.pcm[0]), b.end)
			}
		}
	}
	t.Logf("%d cuts", cuts)
}

// TestEveryByteFlipAgree flips each byte of two small fixtures, one
// at a time, and compares how a seekable and a forward-only input end.
func TestEveryByteFlipAgree(t *testing.T) {
	flips := 0
	opened := map[string]int{}
	for _, name := range []string{"48000-2.1.thd", "96000-stereo.thd", "48000-71-objects.thd"} {
		data := mustBytes(t, name)
		step := 1
		if len(data) > 12000 {
			step = 3
		}
		for i := 0; i < len(data); i += step {
			for _, mask := range []byte{0x01, 0x80} {
				bad := bytes.Clone(data)
				bad[i] ^= mask
				a := run[int32](t, bad, false)
				b := run[int32](t, bad, i%2 == 0)
				flips++
				if (a.openErr == nil) != (b.openErr == nil) || a.openErr != nil && class(a.openErr) != class(b.openErr) {
					t.Fatalf("%s byte %d ^%#x: seekable %v, other %v", name, i, mask, a.openErr, b.openErr)
				}
				if a.openErr != nil {
					opened[class(a.openErr)]++
					continue
				}
				if !sameBlocks(a.pcm, b.pcm) || class(a.end) != class(b.end) {
					t.Fatalf("%s byte %d ^%#x: seekable %d frames (%v), other %d frames (%v)",
						name, i, mask, len(a.pcm[0]), a.end, len(b.pcm[0]), b.end)
				}
				opened["opened/"+class(a.end)]++
			}
		}
	}
	t.Logf("%d flips: %v", flips, opened)
}

// TestDamagedStreamsMatchLegacy joins streams that disagree and edits
// framing and sync words, and compares how a seekable and a forward-only input end.
func TestDamagedStreamsMatchLegacy(t *testing.T) {
	s51 := mustBytes(t, "48000-51.thd")
	s51Units := units(t, s51)
	s71 := mustBytes(t, "48000-71.thd")
	stereo := mustBytes(t, "96000-stereo.thd")
	obj := mustBytes(t, "48000-71-objects.thd")
	s30 := mustBytes(t, "48000-3.0.thd")
	mutate := func(data []byte, edit func([]byte)) []byte {
		out := bytes.Clone(data)
		edit(out)
		return out
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	at := func(n int) int { // Offset of access unit n.
		off := 0
		for _, u := range s51Units[:n] {
			off += len(u)
		}
		return off
	}
	cases := []struct {
		name  string
		data  []byte
		opens bool
	}{
		{"first access unit starts without a major sync", s51[at(1):], false},
		{"major sync CRC", mutate(s51, func(b []byte) { b[20] ^= 1 }), false},
		{"FBB major sync first", mutate(s51, func(b []byte) { b[7] = 0xbb }), false},
		{"FBB major sync second restart", mutate(s51, func(b []byte) { b[at(30)+7] = 0xbb }), true},
		{"rate code 3 first", mutate(s51, func(b []byte) { b[8] = b[8]&15 | 3<<4 }), false},
		{"length word of the second unit is 0", mutate(s51, func(b []byte) { b[at(1)], b[at(1)+1] = 0, 0 }), true},
		{"length word of the second unit is 3 words", mutate(s51, func(b []byte) { b[at(1)], b[at(1)+1] = 0, 3 }), true},
		{"length word of the second unit grows", mutate(s51, func(b []byte) { b[at(1)+1]++ }), true},
		{"length word of the second unit shrinks", mutate(s51, func(b []byte) { b[at(1)+1]-- }), true},
		{"length word of the first unit is 0", mutate(s51, func(b []byte) { b[0], b[1] = 0, 0 }), false},
		{"input timing changes", mutate(s51, func(b []byte) { b[at(2)+2] ^= 0xff }), true},
		{"parity of the third unit", mutate(s51, func(b []byte) { b[at(2)+4] ^= 0x10 }), true},
		{"payload of the third unit", mutate(s51, func(b []byte) { b[at(2)+40] ^= 0x55 }), true},
		{"5.1 then 5.1", join(s51, s51), true},
		{"5.1 then 7.1", join(s51, s71), true},
		{"7.1 then 5.1", join(s71, s51), true},
		{"5.1 then stereo 96 kHz", join(s51, stereo), true},
		{"stereo 96 kHz then 5.1", join(stereo, s51), true},
		{"3.0 then objects", join(s30, obj), true},
		{"objects then 3.0", join(obj, s30), true},
		{"timestamp then 5.1", join(timestamp(), s51), true},
		{"timestamp in the middle", join(s51, timestamp(), s51), true},
		{"timestamp with a wrong sync word", join([]byte{1, 2}, timestamp()[2:], s51), false},
		{"timestamp alone", timestamp(), false},
		{"timestamp and a short unit", join(timestamp(), s51[:6]), false},
		{"garbage after the stream", join(s51, bytes.Repeat([]byte{0x55}, 20)), true},
		{"one byte after the stream", join(s51, []byte{0x01}), true},
		{"zeros after the stream", join(s51, make([]byte, 100)), true},
		{"a length word alone after the stream", join(s51, []byte{0x00, 0x04}), true},
		{"unit cut in the middle", s51[:at(5)+20], true},
	}
	for _, c := range cases {
		for _, forward := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forward=%v", c.name, forward), func(t *testing.T) {
				a := run[int32](t, c.data, false)
				b := run[int32](t, c.data, forward)
				if (a.openErr == nil) != (b.openErr == nil) || (a.openErr == nil) != c.opens {
					t.Fatalf("seekable error %v, other error %v, opens %v", a.openErr, b.openErr, c.opens)
				}
				if a.openErr != nil {
					if class(a.openErr) != class(b.openErr) {
						t.Fatalf("open: seekable %v, other %v", a.openErr, b.openErr)
					}
					return
				}
				if class(a.end) != class(b.end) {
					t.Fatalf("end: seekable %v, other %v", a.end, b.end)
				}
				if !sameBlocks(a.pcm, b.pcm) {
					t.Fatalf("PCM differs: seekable %d frames (%v), other %d frames (%v)", len(a.pcm[0]), a.end, len(b.pcm[0]), b.end)
				}
				t.Logf("%d frames, end %s", len(b.pcm[0]), class(b.end))
			})
		}
	}
}

var _ = io.EOF
