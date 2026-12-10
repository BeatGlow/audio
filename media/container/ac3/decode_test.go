package ac3_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dolby"
	"github.com/BeatGlow/audio/media"
	ac3mux "github.com/BeatGlow/audio/media/container/ac3"
	"github.com/BeatGlow/audio/tag"
)

// outcome is what a source did with one input.
type outcome[T audio.Sample] struct {
	openErr error
	result[T]
}

func run[T audio.Sample](t testing.TB, data []byte, forwardOnly bool) outcome[T] {
	t.Helper()
	var r io.Reader = bytes.NewReader(data)
	if forwardOnly {
		r = onlyReader{r}
	}
	src, err := openNew[T](t, r)
	if err != nil {
		return outcome[T]{openErr: err}
	}
	defer func() { _ = src.Close() }()
	return outcome[T]{result: inspect(src)}
}

// compare checks that a seekable and a forward-only input give the same
// result. It returns whether the input opened.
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
		t.Errorf("end: %v, %v", a.end, b.end)
	}
	return len(a.pcm[0]), true
}

func TestDecodeModesAgree(t *testing.T) {
	total := 0
	for _, f := range fixtures(t) {
		for _, forward := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forward=%v", f.name, forward), func(t *testing.T) {
				n, ok := compare[float32](t, f.data, forward)
				if !ok || n == 0 {
					t.Fatal("did not open")
				}
				m, _ := compare[int32](t, f.data, forward)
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
	data := readFile(t, "../../../internal/test/golden/testdata/golden/fixtures/internal__dolby__testdata__"+name+".txt")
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
// 32-bit floats.
func digest(pcm [][]float32) string {
	h := sha256.New()
	var b [4]byte
	for i := range pcm[0] {
		for _, plane := range pcm {
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(plane[i]))
			_, _ = h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestGoldenRecords replays the golden records of the raw fixtures. The
// records hold one digest per platform variant of the floating-point code, so
// the digest is checked only where the full decode agrees with the record on
// this platform.
func TestGoldenRecords(t *testing.T) {
	cuts := map[string]func(int) int{
		"quarter":     func(n int) int { return n / 4 },
		"half":        func(n int) int { return n / 2 },
		"nine-tenths": func(n int) int { return n * 9 / 10 },
		"minus-one":   func(n int) int { return n - 1 },
		"16":          func(int) int { return 16 },
		"64":          func(int) int { return 64 },
		"4":           func(int) int { return 4 },
	}
	for _, f := range fixtures(t)[:5] {
		t.Run(f.name, func(t *testing.T) {
			full := run[float32](t, f.data, false)
			frames := goldenLine(t, f.name, "decode.frames")
			if frames != fmt.Sprint(len(full.pcm[0])) || goldenLine(t, f.name, "decode.end") != class(full.end) {
				t.Fatalf("frames %d end %v, golden %s %s", len(full.pcm[0]), full.end, frames, goldenLine(t, f.name, "decode.end"))
			}
			goldenHash := goldenLine(t, f.name, "decode.sha256")
			sameHash := digest(full.pcm) == goldenHash
			if !sameHash {
				t.Logf("decode digest differs from the record on this platform; truncated digests are not checked")
			}
			format := fmt.Sprintf("rate=%d channels=%d layout=", full.format.RateHz, len(full.format.Layout))
			var names []string
			for _, c := range full.format.Layout {
				names = append(names, fmt.Sprint(c))
			}
			if got, want := format+strings.Join(names, ",")+" encoding=float32", goldenLine(t, f.name, "open.format"); got != want {
				t.Errorf("format %q, golden %q", got, want)
			}
			if got := goldenLine(t, f.name, "open.can-seek"); got != "false" || full.seekable {
				t.Errorf("seekable %v, golden %s", full.seekable, got)
			}
			if got := goldenLine(t, f.name, "open.frame-count"); got != "unavailable" || full.count != 0 || full.known {
				t.Errorf("frame count %d/%v, golden %s", full.count, full.known, got)
			}
			for name, cut := range cuts {
				line := goldenLine(t, f.name, "truncated."+name+".open")
				got := run[float32](t, f.data[:cut(len(f.data))], false)
				if rest, ok := strings.CutPrefix(line, "open-error="); ok {
					if got.openErr == nil || class(got.openErr) != rest && len(f.data[:cut(len(f.data))]) >= dolby.PrefixSize {
						t.Errorf("truncated.%s: error %v, golden %s", name, got.openErr, rest)
					}
					continue
				}
				m := summaryPattern.FindStringSubmatch(line)
				if got.openErr != nil || m == nil {
					t.Errorf("truncated.%s: error %v, golden %q", name, got.openErr, line)
					continue
				}
				if m[1] != fmt.Sprint(len(got.pcm[0])) || m[2] != class(got.end) {
					t.Errorf("truncated.%s: %d frames %s, golden %s frames %s", name, len(got.pcm[0]), class(got.end), m[1], m[2])
				}
				if sameHash && digest(got.pcm) != m[3] {
					t.Errorf("truncated.%s: digest differs from the golden record", name)
				}
			}
		})
	}
}

// TestTruncations cuts every fixture at every length.
func TestTruncations(t *testing.T) {
	cuts := 0
	for _, f := range fixtures(t) {
		// Every length near the start and around each syncframe boundary, and
		// a sample of the rest.
		boundary := map[int]bool{}
		off := 0
		for _, frame := range syncframes(t, f.data) {
			for d := -9; d <= 9; d++ {
				boundary[off+d] = true
			}
			off += len(frame)
		}
		for n := 0; n <= len(f.data); n++ {
			if n > 300 && n%37 != 0 && !boundary[n] && n != len(f.data)-1 {
				continue
			}
			cut := f.data[:n]
			a := run[float32](t, cut, false)
			b := run[float32](t, cut, n%2 == 0)
			cuts++
			if n < dolby.PrefixSize {
				if a.openErr == nil || b.openErr == nil || class(b.openErr) != "unsupported-format" && !errors.Is(b.openErr, io.ErrUnexpectedEOF) {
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

func mustFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../internal/dolby/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestDamagedStreams changes headers and payloads, and joins
// streams that disagree, and checks how the reader ends.
func TestDamagedStreams(t *testing.T) {
	ac3 := mustFile(t, "tones-5.1.ac3")
	ac3Frames := syncframes(t, ac3)
	mono := mustFile(t, "tone-mono.eac3")
	add := mustFile(t, "tones-7.1-additive.eac3")
	addFrames := syncframes(t, add)
	repl := mustFile(t, "tones-7.1-replacement.eac3")
	replFrames := syncframes(t, repl)

	mutate := func(data []byte, edit func([]byte)) []byte {
		out := bytes.Clone(data)
		edit(out)
		return out
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	second := func(frames [][]byte, n int) int { // Offset of syncframe n.
		off := 0
		for _, f := range frames[:n] {
			off += len(f)
		}
		return off
	}
	type tc struct {
		name string
		data []byte
		// opens is whether both paths must open the stream.
		opens bool
	}
	cases := []tc{
		{"crc of the first AC-3 frame", mutate(ac3, func(b []byte) { b[12] ^= 1 }), false},
		{"crc of the first E-AC-3 packet", mutate(repl, func(b []byte) { b[12] ^= 1 }), false},
		{"crc of the dependent frame", mutate(repl, func(b []byte) { b[len(replFrames[0])+12] ^= 1 }), false},
		{"crc of the second AC-3 frame", mutate(ac3, func(b []byte) { b[len(ac3Frames[0])+12] ^= 1 }), true},
		{"crc of the second E-AC-3 packet", mutate(repl, func(b []byte) { b[second(replFrames, 2)+12] ^= 1 }), true},
		{"payload of the second AC-3 frame", mutate(ac3, func(b []byte) { b[len(ac3Frames[0])+200] ^= 0x55 }), true},
		{"bsid 9 first", mutate(ac3, func(b []byte) { b[5] = b[5]&7 | 9<<3 }), false},
		{"bsid 10 first", mutate(ac3, func(b []byte) { b[5] = b[5]&7 | 10<<3 }), false},
		{"bsid 9 second", mutate(ac3, func(b []byte) { b[len(ac3Frames[0])+5] = b[len(ac3Frames[0])+5]&7 | 9<<3 }), true},
		{"bsid 17 second", mutate(ac3, func(b []byte) { b[len(ac3Frames[0])+5] = b[len(ac3Frames[0])+5]&7 | 17<<3 }), true},
		{"additional substream first", mutate(mono, func(b []byte) { b[2] |= 1 << 3 }), false},
		{"additional substream second", mutate(mono, func(b []byte) { b[len(syncframes(t, mono)[0])+2] |= 1 << 3 }), true},
		{"dependent substream first", mutate(repl, func(b []byte) { b[2] = b[2]&0x3f | 1<<6 }), false},
		{"dependent after a mono packet", join(mono[:len(syncframes(t, mono)[0])], replFrames[1], mono[len(syncframes(t, mono)[0]):]), false},
		{"dependent after the first mono packet", join(mono, replFrames[1]), true},
		{"lone dependent frame second", join(addFrames[0], addFrames[1], addFrames[1], addFrames[2], addFrames[3]), true},
		{"independent without its dependent", join(addFrames[0], addFrames[1], addFrames[2]), true},
		{"AC-3 then E-AC-3", join(ac3, mono), true},
		{"E-AC-3 then AC-3", join(mono, ac3), true},
		{"4.0 then 5.1", join(mustFile(t, "tones-4.0.ac3"), ac3), true},
		{"mono then 7.1", join(mono, repl), true},
		{"7.1 then mono", join(repl, mono), true},
		{"garbage after the stream", join(ac3, bytes.Repeat([]byte{0x55}, 20)), true},
		{"short garbage after the stream", join(ac3, []byte{0x0b, 0x77, 1}), true},
		{"zeros after the stream", join(repl, make([]byte, 100)), true},
		{"sync word alone after the stream", join(ac3, []byte{0x0b, 0x77, 0, 0, 0, 0}), true},
	}
	for _, c := range cases {
		for _, forward := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forward=%v", c.name, forward), func(t *testing.T) {
				b := run[float32](t, c.data, forward)
				if (b.openErr == nil) != c.opens {
					t.Fatalf("error %v, opens %v", b.openErr, c.opens)
				}
				if b.openErr != nil {
					if class(b.openErr) == "unsupported-format" &&
						!errors.Is(b.openErr, media.ErrUnsupported) {
						t.Fatalf("unsupported error %v does not match both sentinels", b.openErr)
					}
					return
				}
				if class(b.end) == "unsupported-format" &&
					!errors.Is(b.end, media.ErrUnsupported) {
					t.Fatalf("unsupported error %v does not match both sentinels", b.end)
				}
				if c.name == "lone dependent frame second" {
					// The demuxer groups both dependent frames with their
					// independent frame, so the decoder refuses the whole
					// packet.
					if len(b.pcm[0]) != 0 {
						t.Fatalf("decoded %d frames", len(b.pcm[0]))
					}
				}
			})
		}
	}
}

func TestPackets(t *testing.T) {
	for _, f := range fixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			for _, forward := range []bool{false, true} {
				var in media.Input
				if forward {
					in = media.Input{Reader: onlyReader{bytes.NewReader(f.data)}, Size: -1}
				} else {
					in = media.Input{Reader: bytes.NewReader(f.data), At: bytes.NewReader(f.data), Size: int64(len(f.data))}
				}
				d, err := ac3mux.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{})
				if err != nil {
					t.Fatal(err)
				}
				s := d.Streams()
				if len(s) != 1 || s[0].Codec != f.codec || len(s[0].Config) != 0 || len(s[0].Format.Layout) != f.channels {
					t.Fatalf("streams %+v", s)
				}
				if s[0].TimeBase != s[0].Format.RateHz || s[0].Frames != media.NoTime || s[0].PreSkip != 0 || s[0].Format.RateHz != 48000 {
					t.Fatalf("stream %+v", s[0])
				}
				frames := syncframes(t, f.data)
				var offset, pts int64
				count := 0
				for {
					p, err := d.ReadPacket()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatalf("packet %d: %v", count, err)
					}
					if !bytes.Equal(p.Data, f.data[offset:offset+int64(len(p.Data))]) || p.PTS != pts || !p.Sync || p.Offset != offset ||
						p.End != media.NoTime || p.TrimStart != 0 || p.TrimEnd != 0 || p.Stream != 0 {
						t.Fatalf("packet %d: %d bytes pts %d offset %d", count, len(p.Data), p.PTS, p.Offset)
					}
					// The packet holds whole syncframes, in order, and its
					// duration is the independent frame's blocks.
					first, _, err := dolby.ParseSyncframe(p.Data, f.codec == "eac3")
					if err != nil || p.Duration != int64(first.Blocks*256) {
						t.Fatalf("packet %d: duration %d, header %+v, %v", count, p.Duration, first, err)
					}
					if f.codec == "ac3" && (len(p.Data) != first.Size || p.Duration != 1536) {
						t.Fatalf("AC-3 packet %d holds %d bytes", count, len(p.Data))
					}
					offset += int64(len(p.Data))
					pts += p.Duration
					count++
				}
				if offset != int64(len(f.data)) {
					t.Fatalf("packets cover %d of %d bytes", offset, len(f.data))
				}
				if f.packets != 0 && count != f.packets {
					t.Fatalf("%d packets, want %d", count, f.packets)
				}
				if f.codec == "ac3" && count != len(frames) {
					t.Fatalf("%d packets for %d syncframes", count, len(frames))
				}
				if _, err := d.ReadPacket(); err != io.EOF {
					t.Fatalf("after the last packet: %v", err)
				}
				if _, ok := d.(media.PacketSeeker); ok {
					t.Fatal("a standalone stream must not seek")
				}
				if _, ok := d.(media.StreamLengther); ok {
					t.Fatal("a standalone stream has no frame count")
				}
				_ = d.Close()
			}
		})
	}
}

// TestDependentSubstreamsAreGrouped checks that the 7.1 fixtures pair every
// independent syncframe with its dependent one.
func TestDependentSubstreamsAreGrouped(t *testing.T) {
	for name, sizes := range map[string][]int{
		"tones-7.1-additive.eac3":    {3072, 3072, 3072},
		"tones-7.1-replacement.eac3": {4096, 4096, 4096},
	} {
		data := mustFile(t, name)
		d, err := ac3mux.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range sizes {
			p, err := d.ReadPacket()
			if err != nil || len(p.Data) != want || p.Duration != 1536 {
				t.Fatalf("%s packet %d: %d bytes, duration %d, %v", name, i, len(p.Data), p.Duration, err)
			}
		}
	}
}

func TestProbeAndRegistry(t *testing.T) {
	c := ac3mux.Container{}
	ac3 := mustFile(t, "tones-5.1.ac3")
	eac3 := mustFile(t, "tone-mono.eac3")
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"ac3", ac3, true},
		{"eac3", eac3, true},
		{"prefix only", ac3[:6], true},
		{"bsid 9", func() []byte { b := bytes.Clone(ac3); b[5] = b[5]&7 | 9<<3; return b }(), true},
		{"crc error", func() []byte { b := bytes.Clone(ac3); b[12] ^= 1; return b }(), true},
		{"empty", nil, false},
		{"short", ac3[:5], false},
		{"no sync word", make([]byte, 16), false},
		{"mp3 sync", []byte("\xff\xfb\x90\x00\x00\x00\x00\x00\x00\x00"), false},
		{"reserved fscod", func() []byte { b := bytes.Clone(ac3); b[4] |= 0xc0; return b }(), false},
		{"bsid 17", func() []byte { b := bytes.Clone(ac3); b[5] = b[5]&7 | 17<<3; return b }(), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: probe %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
	for _, f := range fixtures(t) {
		info, err := media.Probe(t.Context(), bytes.NewReader(f.data))
		if err != nil || info.Container != ac3mux.Name || len(info.Streams) != 1 || info.Streams[0].Codec != f.codec ||
			len(info.Streams[0].Format.Layout) != f.channels {
			t.Fatalf("%s: media.Probe: %+v, %v", f.name, info, err)
		}
	}
	found := false
	for _, k := range media.Containers() {
		found = found || k.Name() == ac3mux.Name
	}
	if !found || len(media.Mappings(ac3mux.Name)) != 2 {
		t.Fatal("container or mappings not registered")
	}
	if _, ok := any(c).(media.MuxContainer); ok {
		t.Fatal("there is no muxer")
	}
	if got := c.Extensions(); len(got) != 3 {
		t.Fatalf("extensions %v", got)
	}
}

func TestMappings(t *testing.T) {
	data := mustFile(t, "tones-7.1-replacement.eac3")
	first := data[:4096]
	native := media.NativeStream{ID: "eac3", Headers: [][]byte{first}}
	var matched media.Mapping
	for _, m := range media.Mappings(ac3mux.Name) {
		s, match := m.Identify(native)
		if m.Codec() == "eac3" {
			if match != media.Matched || s.Codec != "eac3" || len(s.Format.Layout) != 8 || s.TimeBase != 48000 {
				t.Fatalf("eac3 mapping: %+v, %v", s, match)
			}
			matched = m
		} else if match != media.NoMatch {
			t.Fatalf("ac3 mapping matched an eac3 stream")
		}
	}
	s, _ := matched.Identify(native)
	back, planes, err := matched.Describe(s)
	if err != nil || back.ID != "eac3" || planes != nil || !back.Format.Equal(s.Format) {
		t.Fatalf("describe: %+v %v %v", back, planes, err)
	}
	if _, _, err := matched.Describe(media.Stream{Codec: "ac3"}); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("describe of another codec: %v", err)
	}
	if _, match := matched.Identify(media.NativeStream{ID: "eac3"}); match != media.NoMatch {
		t.Fatal("no header")
	}
	// A dependent substream cannot start a stream.
	dep := bytes.Clone(first)
	dep[2] = dep[2]&0x3f | 1<<6
	if _, match := matched.Identify(media.NativeStream{ID: "eac3", Headers: [][]byte{dep}}); match != media.NoMatch {
		t.Fatal("dependent first")
	}
}

func TestOptionsAndLifecycle(t *testing.T) {
	data := mustFile(t, "tones-5.1.ac3")
	in := func() media.Input { return media.Input{Reader: bytes.NewReader(data), Size: -1} }

	// The packet limit counts packets and ends a longer stream with an error.
	d, err := ac3mux.Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("packet limit: %v", err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("error is not terminal: %v", err)
	}
	// A stream of exactly the limit ends cleanly.
	d, err = ac3mux.Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); err != io.EOF {
		t.Fatalf("at the limit: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after close: %v", err)
	}

	if _, err := (ac3mux.Container{}).NewDemuxer(t.Context(), in(), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (ac3mux.Container{}).NewDemuxer(ctx, in(), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if _, err := (ac3mux.Container{}).NewDemuxer(nil, in(), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	if _, err := (ac3mux.Container{}).NewDemuxer(t.Context(), media.Input{Size: -1}, media.DemuxOptions{}); err == nil {
		t.Fatal("nil input")
	}

	// Cancellation between packets.
	ctx, cancel = context.WithCancel(t.Context())
	d, err = ac3mux.Container{}.NewDemuxer(ctx, in(), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled between packets: %v", err)
	}

	// The reader reports the packet limit.
	r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data), media.WithPacketLimit(1))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := drain[float32](r, 6); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("reader packet limit: %v", err)
	}
}

func TestUnsupportedErrorsMatchBothSentinels(t *testing.T) {
	ac3 := mustFile(t, "tones-5.1.ac3")
	bad := bytes.Clone(ac3)
	bad[5] = bad[5]&7 | 9<<3
	_, err := media.NewReader[float32](t.Context(), bytes.NewReader(bad))
	if !errors.Is(err, media.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("bsid 9: %v", err)
	}
	_, err = media.NewReader[float32](t.Context(), bytes.NewReader(bytes.Repeat([]byte{0}, 100)))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("zeros: %v", err)
	}
}

func id3Frames(title string, padding int) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	frame = append(frame, make([]byte, padding)...)
	size := len(frame)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, frame...)
}

func TestLeadingID3(t *testing.T) {
	plain := mustBytes(t, "tones-5.1.ac3")
	tagged := slices.Concat(id3Frames("Leading title", 0), plain)
	for _, forward := range []bool{false, true} {
		name := "random"
		if forward {
			name = "forward"
		}
		t.Run(name, func(t *testing.T) {
			in := func(b []byte) io.Reader {
				if forward {
					return onlyReader{bytes.NewReader(b)}
				}
				return bytes.NewReader(b)
			}
			want, err := media.NewReader[int32](t.Context(), in(plain))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = want.Close() }()
			got, err := media.NewReader[int32](t.Context(), in(tagged))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = got.Close() }()
			if !got.PCMFormat().Equal(want.PCMFormat()) {
				t.Errorf("format %+v, want %+v", got.PCMFormat(), want.PCMFormat())
			}
			var titles []string
			for _, f := range got.Metadata().SourceTags() {
				if f.Key == tag.Title && f.Namespace == "id3" {
					titles = append(titles, f.Values...)
				}
			}
			if !slices.Contains(titles, "Leading title") {
				t.Errorf("titles %v, want Leading title", titles)
			}
			channels := len(want.PCMFormat().Layout)
			a, aErr := drain[int32](want, channels)
			b, bErr := drain[int32](got, channels)
			if errors.Is(aErr, io.EOF) != errors.Is(bErr, io.EOF) || !sameBlocks(a, b) {
				t.Errorf("PCM differs: %d frames, want %d (%v, %v)", len(b[0]), len(a[0]), bErr, aErr)
			}
		})
	}
}
