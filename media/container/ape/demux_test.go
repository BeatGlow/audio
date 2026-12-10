package ape_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	apecore "github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ape"
)

func input(data []byte) media.Input {
	return media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
}

func newDemuxer(t testing.TB, data []byte, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	d, err := ape.Container{}.NewDemuxer(t.Context(), input(data), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// TestPackets checks the packet stream of every fixture: one packet per
// frame, contiguous times, the final frame's short length, offsets inside
// the audio, and the configuration bytes.
func TestPackets(t *testing.T) {
	frames := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			h, err := apecore.Read(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			d := newDemuxer(t, data, media.DemuxOptions{})
			s := d.Streams()
			if len(s) != 1 || s[0].Codec != "ape" || s[0].TimeBase != h.Rate || s[0].PreSkip != 0 {
				t.Fatalf("streams = %+v", s)
			}
			if !bytes.Equal(s[0].Config, data[:h.ConfigSize()]) {
				t.Fatalf("config is not the file's first %d bytes", h.ConfigSize())
			}
			total := (h.Frames-1)*h.FrameBlocks + h.FinalBlocks
			if s[0].Frames != total {
				t.Fatalf("frames = %d, want %d", s[0].Frames, total)
			}
			if n, ok := d.(media.StreamLengther).StreamLength(0); !ok || n != total {
				t.Fatalf("FrameCount = %d, %v", n, ok)
			}
			var pts int64
			for i := range h.Frames {
				p, err := d.ReadPacket()
				if err != nil {
					t.Fatalf("packet %d: %v", i, err)
				}
				want := h.FrameBlocks
				if i == h.Frames-1 {
					want = h.FinalBlocks
				}
				if p.PTS != pts || p.Duration != want || !p.Sync || p.Stream != 0 || p.End != media.NoTime ||
					p.TrimStart != 0 || p.TrimEnd != 0 {
					t.Fatalf("packet %d = %+v, want pts %d duration %d", i, p, pts, want)
				}
				if p.Offset < h.AudioStart || p.Offset > h.AudioEnd || len(p.Data) < 5 || (len(p.Data)-1)%4 != 0 || p.Data[0] >= 56 {
					t.Fatalf("packet %d offset %d, %d bytes, first byte %d", i, p.Offset, len(p.Data), p.Data[0])
				}
				pts += p.Duration
				frames++
			}
			if _, err := d.ReadPacket(); err != io.EOF {
				t.Fatalf("after the last packet: %v", err)
			}
			if pts != total {
				t.Fatalf("packets cover %d samples, want %d", pts, total)
			}
		})
	}
	t.Logf("%d frames", frames)
}

// TestSeekPacket lands on frame starts, and the next packet is that frame.
func TestSeekPacket(t *testing.T) {
	for _, name := range []string{"normal16-seek", "archive3800-fast-seek", "archive3920-high-short", "surround7-24", "fast8"} {
		data := readFixture(t, name)
		h, _ := apecore.Read(bytes.NewReader(data), int64(len(data)))
		total := (h.Frames-1)*h.FrameBlocks + h.FinalBlocks
		d := newDemuxer(t, data, media.DemuxOptions{})
		sk := d.(media.PacketSeeker)
		for _, pts := range []int64{0, 1, h.FrameBlocks - 1, h.FrameBlocks, h.FrameBlocks + 1, total - h.FinalBlocks, total - 1, total, total + 50, 5} {
			if pts < 0 {
				continue
			}
			landed, err := sk.SeekPacket(0, pts)
			if err != nil {
				t.Fatalf("%s seek %d: %v", name, pts, err)
			}
			wantLanded := min(pts/h.FrameBlocks*h.FrameBlocks, total)
			if pts >= total {
				wantLanded = total
			}
			if landed != wantLanded {
				t.Fatalf("%s seek %d landed %d, want %d", name, pts, landed, wantLanded)
			}
			p, err := d.ReadPacket()
			if landed == total {
				if err != io.EOF {
					t.Fatalf("%s seek %d: %v, want EOF", name, pts, err)
				}
				continue
			}
			if err != nil || p.PTS != landed {
				t.Fatalf("%s seek %d: packet %+v, %v", name, pts, p, err)
			}
		}
		if _, err := sk.SeekPacket(0, -1); err == nil {
			t.Fatal("negative seek succeeded")
		}
		if _, err := sk.SeekPacket(1, 0); err == nil {
			t.Fatal("seek in a missing stream succeeded")
		}
	}
}

func TestDemuxerRefusals(t *testing.T) {
	data := readFixture(t, "fast8")
	c := ape.Container{}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{}); !errors.Is(err, media.ErrSeekRequired) {
		t.Errorf("forward-only input: %v", err)
	}
	if _, err := c.NewDemuxer(t.Context(), input(data), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
	if _, err := c.NewDemuxer(nil, input(data), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := cancelable(t)
	cancel()
	if _, err := c.NewDemuxer(ctx, input(data), media.DemuxOptions{}); !errors.Is(err, ctx.Err()) {
		t.Errorf("canceled: %v", err)
	}
	// A bad version, and a damaged header, are not this format.
	bad := slices.Clone(data)
	binary.LittleEndian.PutUint16(bad[4:], 3999)
	if ok, _ := c.Probe(t.Context(), bytes.NewReader(bad), int64(len(bad))); ok {
		t.Error("probe accepts an unsupported version")
	}
	if _, err := c.NewDemuxer(t.Context(), input(bad), media.DemuxOptions{}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("unsupported version: %v", err)
	}

	d := newDemuxer(t, data, media.DemuxOptions{PacketLimit: 1})
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != io.EOF { // One frame: the end wins over the limit.
		t.Errorf("packet limit at the end: %v", err)
	}
	long := readFixture(t, "normal16-seek")
	d = newDemuxer(t, long, media.DemuxOptions{PacketLimit: 1})
	_, _ = d.ReadPacket()
	if h, _ := apecore.Read(bytes.NewReader(long), int64(len(long))); h.Frames > 1 {
		if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
			t.Errorf("packet limit: %v", err)
		}
	}
	_ = d.Close()
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("read after close: %v", err)
	}
}

// TestProbe accepts the fixtures and rejects a MOD file titled "MAC attack".
func TestProbe(t *testing.T) {
	c := ape.Container{}
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		if ok, err := c.Probe(t.Context(), bytes.NewReader(data), int64(len(data))); !ok || err != nil {
			t.Errorf("%s: probe = %v, %v", name, ok, err)
		}
	}
	mod := make([]byte, 2048)
	copy(mod, "MAC attack")
	for _, junk := range [][]byte{nil, []byte("MAC "), mod, bytes.Repeat([]byte{'M'}, 100)} {
		if ok, _ := c.Probe(t.Context(), bytes.NewReader(junk), int64(len(junk))); ok {
			t.Errorf("probe accepts %q", junk[:min(len(junk), 12)])
		}
	}
}

func TestRegistration(t *testing.T) {
	var found bool
	for _, c := range media.Containers() {
		if c.Name() == ape.Name {
			found = true
			if !slices.Equal(c.Extensions(), []string{".ape", ".mac"}) {
				t.Errorf("extensions = %v", c.Extensions())
			}
		}
	}
	if !found {
		t.Error("container not registered")
	}
	if _, ok := media.LookupCodec("ape"); !ok {
		t.Error("codec not registered")
	}
	if ms := media.Mappings(ape.Name); len(ms) != 1 || ms[0].Codec() != "ape" {
		t.Errorf("mappings = %v", ms)
	}
}

// TestMappingRoundTrip turns each fixture's stream into a native stream and
// back.
func TestMappingRoundTrip(t *testing.T) {
	m := media.Mappings(ape.Name)[0]
	for _, name := range fixtureNames(t) {
		d := newDemuxer(t, readFixture(t, name), media.DemuxOptions{})
		s := d.Streams()[0]
		n, planes, err := m.Describe(s)
		if err != nil || planes != nil {
			t.Fatalf("%s: %v %v", name, planes, err)
		}
		got, match := m.Identify(n)
		if match != media.Matched || got.Frames != s.Frames || got.TimeBase != s.TimeBase ||
			!bytes.Equal(got.Config, s.Config) || !got.Format.Equal(s.Format) || got.NativeID != s.NativeID {
			t.Fatalf("%s: %+v, want %+v", name, got, s)
		}
	}
	if _, match := m.Identify(media.NativeStream{ID: "MAC 3990", Headers: [][]byte{[]byte("MAC ")}}); match != media.NoMatch {
		t.Error("identified a short header")
	}
	if _, _, err := m.Describe(media.Stream{Codec: "flac"}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("describe flac: %v", err)
	}
}

func TestMetadataModes(t *testing.T) {
	data := tagged(t, 2000, true)
	for mode, art := range map[media.MetadataMode]int{media.MetadataAll: 1, media.MetadataTextOnly: 0, media.MetadataNone: 0} {
		d := newDemuxer(t, data, media.DemuxOptions{Metadata: mode})
		m := d.(media.MetadataSource).Metadata()
		if len(m.Artwork()) != art {
			t.Errorf("mode %d: %d pictures", mode, len(m.Artwork()))
		}
		if (mode == media.MetadataNone) != (m.Title() == "") {
			t.Errorf("mode %d: title %q", mode, m.Title())
		}
		if got := d.(media.MetadataSource).TakeMetadataUpdates(); got != nil {
			t.Errorf("updates %v", got)
		}
	}
}

func appendItem(dst []byte, name string, flags uint32, value []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(value)))
	dst = binary.LittleEndian.AppendUint32(dst, flags)
	return append(append(append(dst, name...), 0), value...)
}

// tagged appends an APE tag of the given version, with cover art if asked,
// and an ID3v1 tag to a fixture.
func tagged(t testing.TB, version uint32, artwork bool) []byte {
	t.Helper()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	title := []byte("Café")
	if version == 1000 {
		title = []byte("Caf\xe9")
	}
	items := appendItem(nil, "Title", 0, title)
	count := uint32(1)
	if artwork {
		items = appendItem(items, "Cover Art (Front)", 2, append([]byte("cover.png\x00"), pngBytes.Bytes()...))
		count++
	}
	footer := make([]byte, 32)
	copy(footer, "APETAGEX")
	le := binary.LittleEndian
	le.PutUint32(footer[8:], version)
	le.PutUint32(footer[12:], uint32(len(items)+len(footer)))
	le.PutUint32(footer[16:], count)
	id3 := make([]byte, 128)
	copy(id3, "TAG")
	copy(id3[33:], "ID3 artist")
	return slices.Concat(readFixture(t, "fast8"), items, footer, id3)
}

// TestTrailers reads APEv1, APEv2 and ID3v1 trailers.
func TestTrailers(t *testing.T) {
	for _, tc := range []struct {
		version uint32
		art     bool
	}{{1000, false}, {2000, false}, {2000, true}} {
		data := tagged(t, tc.version, tc.art)
		b, err := run(t, data, false, openNew[int32])
		if err != nil {
			t.Fatal(err)
		}
		if plain, _ := run(t, readFixture(t, "fast8"), false, openNew[int32]); !sameBlocks(plain.pcm, b.pcm) {
			t.Fatalf("PCM differs after a trailer")
		}
		if b.meta.Title() != "Café" || !slices.Equal(b.meta.Artists(), []string{"ID3 artist"}) {
			t.Fatalf("title %q artists %v", b.meta.Title(), b.meta.Artists())
		}
		if tc.art && len(b.meta.Artwork()) != 1 {
			t.Fatal("artwork lost")
		}
	}
}

// id3Tag builds an ID3v2.4 tag of text frames.
func id3Tag(frames ...[2]string) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f[0]...)
		body = append(body, 0, 0, 0, byte(len(f[1])+1), 0, 0, 3)
		body = append(body, f[1]...)
	}
	size := len(body)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, body...)
}

// TestLeadingID3 replays the golden id3-prefix lines of every fixture and
// decodes the tagged file. The leading tag is the golden one.
func TestLeadingID3(t *testing.T) {
	lead := id3Tag([2]string{"TIT2", "Golden leading title"}, [2]string{"TPE1", "Golden leading artist"})
	checked := 0
	for _, name := range fixtureNames(t) {
		plain := readFixture(t, name)
		data := slices.Concat(lead, plain)
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "float") {
				compare[float32](t, data, false)
				compare[float32](t, data, true)
			} else {
				compare[int32](t, data, false)
				compare[int32](t, data, true)
			}
			// Seeking works with the tag in front.
			checkSeeksData(t, name, data)

			src, err := openNew[int32](t, bytes.NewReader(data))
			if name == "float-stereo" {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = src.Close() }()
			m := src.Metadata()
			if plainMeta, _ := run(t, plain, false, openNew[int32]); plainMeta.meta.Title() != "" {
				// The payload's own tags come first.
				return
			}
			if m.Title() != "Golden leading title" || !slices.Equal(m.Artists(), []string{"Golden leading artist"}) {
				t.Errorf("title %q artists %v", m.Title(), m.Artists())
			}
			pcm, end := drain[int32](src, len(src.PCMFormat().Layout), 777)
			want := func(key string) string { return mustGolden(t, name, key) }
			if line, ok := goldenLine(t, name, "id3-prefix.open"); ok {
				mm := regexp.MustCompile(`frames=(\d+) end=(\S+) sha256=([0-9a-f]+)`).FindStringSubmatch(line)
				if mm == nil || mm[1] != fmt.Sprint(len(pcm[0])) || mm[2] != class(end) || mm[3] != digest(pcm) {
					t.Errorf("id3-prefix.open: %d frames %s, golden %q", len(pcm[0]), class(end), line)
				}
			}
			_, ferr := openNew[int32](t, onlyReader{bytes.NewReader(data)})
			if got, w := "open-error="+class(ferr), want("id3-prefix.forward"); got != w {
				t.Errorf("id3-prefix.forward = %q, golden %q", got, w)
			}
			if got, w := fmt.Sprint(len(m.SourceTags())), want("id3-prefix.metadata.tags"); got != w {
				t.Errorf("id3-prefix.metadata.tags = %s, golden %s", got, w)
			}
			for i, f := range m.SourceTags() {
				w := want(fmt.Sprintf("id3-prefix.metadata.tag%03d", i))
				if !strings.Contains(w, fmt.Sprintf("name=%q", f.Name)) || !strings.Contains(w, f.Values[0]) {
					t.Errorf("tag %d = %+v, golden %s", i, f, w)
				}
			}
			checked++
		})
	}
	t.Logf("%d fixtures with a leading tag", checked)
}

// TestSeekCrossesTheFourGiBOffsetWrap builds a sparse file whose frame table
// wraps at 4 GiB and checks the seek.
func TestSeekCrossesTheFourGiBOffsetWrap(t *testing.T) {
	original := readFixture(t, "normal16-seek")
	le := binary.LittleEndian
	table := le.Uint32(original[8:]) + le.Uint32(original[12:])
	first := le.Uint32(original[table:])
	second := le.Uint32(original[table+4:])
	const newEntryBytes = 4
	head := slices.Concat(original[:table+8], make([]byte, newEntryBytes), original[table+8:first])
	newFirst := uint32(len(head))
	const nearWrap = 1<<32 - 8
	audioBytes := le.Uint64(original[24:])
	le.PutUint32(head[16:], 3*4)
	le.PutUint32(head[64:], 3)
	le.PutUint64(head[24:], nearWrap+audioBytes-uint64(newFirst))
	le.PutUint32(head[table:], newFirst)
	le.PutUint32(head[table+4:], nearWrap)
	le.PutUint32(head[table+8:], uint32((uint64(nearWrap)+uint64(second-first))&math.MaxUint32))
	file, err := os.Create(filepath.Join(t.TempDir(), "wrapped.ape"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if _, err := file.WriteAt(head, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteAt(original[first:], nearWrap); err != nil {
		t.Fatal(err)
	}
	cur, err := media.NewReader[int32](t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.(audio.FrameSeeker).SeekFrame(2*73728 - 2); err != nil {
		t.Fatal(err)
	}
	ng, _ := readSome[int32](cur, 2, 4)
	if !slices.Equal(ng[0], []int32{0, 0, 17025, 23113}) || !slices.Equal(ng[1], []int32{0, 0, -25998, -8937}) {
		t.Fatalf("seek across the wrap returned %v", ng)
	}
}

// TestFloatVersions checks that the version change does not alter the bits.
func TestFloatVersions(t *testing.T) {
	for _, version := range []uint16{3990, 4110} {
		data := readFixture(t, "float-stereo")
		binary.LittleEndian.PutUint16(data[4:], version)
		if _, ok := compare[float32](t, data, false); !ok {
			t.Fatal("did not open")
		}
	}
}

func TestExtensionsAreLowerCase(t *testing.T) {
	for _, e := range (ape.Container{}).Extensions() {
		if !strings.HasPrefix(e, ".") || e != strings.ToLower(e) {
			t.Errorf("extension %q", e)
		}
	}
}

func TestProbeDescribesForwardOnlyInput(t *testing.T) {
	data := readFixture(t, "fast8")
	info, err := media.Probe(t.Context(), struct{ io.Reader }{bytes.NewReader(data)})
	if err != nil {
		t.Fatal(err)
	}
	random, err := media.Probe(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "ape" || len(info.Streams) != 1 || info.Streams[0].Codec != "ape" {
		t.Fatalf("forward-only info = %+v", info)
	}
	if got, want := info.Streams[0].Format, random.Streams[0].Format; got.RateHz != want.RateHz || len(got.Layout) != len(want.Layout) {
		t.Fatalf("forward-only format %+v, random access %+v", got, want)
	}
	// Decoding the stream needs random access.
	_, err = media.NewReader[int16](t.Context(), struct{ io.Reader }{bytes.NewReader(data)})
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("forward-only NewReader = %v", err)
	}
	// An input cut inside the signature is reported as cut short.
	if ok, err := (ape.Container{}).Probe(t.Context(), bytes.NewReader(data[:4]), 4); ok || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Probe of 4 bytes = %v, %v", ok, err)
	}
}
