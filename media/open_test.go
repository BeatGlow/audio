package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

func titleMeta(title string) tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Namespace: "rd", Name: "TITLE", Values: []string{title}, Key: tag.Title}}, nil)
}

func TestProbe(t *testing.T) {
	s := &rdScenario{
		streams: []media.Stream{rdStream("")},
		packets: rdPackets(0, 4, 2, 0),
		meta:    true,
		file:    titleMeta("file"),
	}
	s.streams[0].Frames = 8
	content := newRDScenario(s)

	src := bytes.NewReader(content)
	_, _ = src.Seek(2, io.SeekStart)
	// A seekable input is left where it started.
	info, err := media.Probe(context.Background(), io.NewSectionReader(src, 0, int64(len(content))))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "rd-fake" || len(info.Streams) != 1 || info.Streams[0].Frames != 8 {
		t.Fatalf("info = %+v", info)
	}
	if info.Metadata.Title() != "file" {
		t.Fatalf("metadata title = %q", info.Metadata.Title())
	}
	if s.closed != 1 {
		t.Fatalf("demuxer closed %d times", s.closed)
	}

	if _, err := media.Probe(context.Background(), struct{ io.Reader }{bytes.NewReader(content)}); err != nil {
		t.Fatalf("forward-only probe: %v", err)
	}
	if _, err := media.Probe(context.Background(), bytes.NewReader([]byte("nothing here"))); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("unknown input: %v", err)
	}
	if _, err := media.Probe(context.Background(), bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Fatalf("empty input: %v", err)
	}
	//nolint:staticcheck // The nil context is the point of the test.
	if _, err := media.Probe(nil, bytes.NewReader(content)); !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
}

func TestProbeOrder(t *testing.T) {
	// The input container wins over a probe, and a sequencer is probed after
	// every container.
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 1, 0)}
	content := newRDScenario(s)
	info, err := media.Probe(context.Background(), rdHandle{bytes.NewReader(content)})
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "rd-input" {
		t.Fatalf("container = %q, want the input container", info.Container)
	}

	info, err = media.Probe(context.Background(), bytes.NewReader([]byte("RDMD\x05")))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "rd-module" || len(info.Streams) != 1 || info.Streams[0].Format.RateHz != 48000 {
		t.Fatalf("sequencer info = %+v", info)
	}
	if info.Metadata.Title() != "module" {
		t.Fatalf("sequencer title = %q", info.Metadata.Title())
	}
}

func TestReaderUnsupportedInput(t *testing.T) {
	_, err := media.NewReader[int16](context.Background(), bytes.NewReader([]byte("no format here")))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("error = %v", err)
	}
}

func TestReaderNestedOpen(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	content := newRDScenario(s)
	nest := func(depth int) []byte {
		return slices.Concat(bytes.Repeat([]byte("RDWP"), depth), content)
	}
	for _, input := range []func([]byte) io.Reader{
		func(b []byte) io.Reader { return bytes.NewReader(b) },
		func(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} },
	} {
		r, err := media.NewReader[int16](context.Background(), input(nest(3)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := readAll(t, r)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, "nested", got, seq[int16](0, 8))
		_ = r.Close()

		_, err = media.NewReader[int16](context.Background(), input(nest(6)))
		if !errors.Is(err, media.ErrNesting) {
			t.Fatalf("too deep: %v", err)
		}
	}
}

func TestReaderPacketLimit(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 10, 0)}
	r := mustReader[int16](t, newRDScenario(s), media.WithPacketLimit(3))
	if s.opts.PacketLimit != 3 {
		t.Fatalf("demuxer limit = %d", s.opts.PacketLimit)
	}
	got, err := readAll(t, r)
	if !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("error = %v", err)
	}
	equal(t, "frames within the limit", got, seq[int16](0, 12))
}

func TestReaderSiblingFiles(t *testing.T) {
	open := func(name string) (io.ReadSeeker, error) { return bytes.NewReader([]byte(name)), nil }
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	_ = mustReader[int16](t, newRDScenario(s), media.WithOpenFile(open), media.WithInputName("a.wv"))
	if s.opts.Name != "a.wv" || s.opts.OpenFile == nil {
		t.Fatalf("options = %+v", s.opts)
	}
	if rs, err := s.opts.OpenFile("b"); err != nil || rs == nil {
		t.Fatalf("OpenFile = %v, %v", rs, err)
	}

	// A plain reader has no file system.
	s = &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	_ = mustReader[int16](t, newRDScenario(s))
	if s.opts.Name != "" || s.opts.OpenFile != nil {
		t.Fatalf("options = %+v", s.opts)
	}

	// A file opens its siblings in its own directory, and cannot leave it.
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/side.txt", []byte("side"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/song.rdfk", newRDScenario(&rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(dir + "/song.rdfk")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	s = rdLookupLast()
	r, err := media.NewReader[int16](context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if s.opts.Name != "song.rdfk" || s.opts.OpenFile == nil {
		t.Fatalf("options = %+v", s.opts)
	}
	side, err := s.opts.OpenFile("side.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(side)
	_ = side.(io.Closer).Close()
	if string(data) != "side" {
		t.Fatalf("sibling = %q", data)
	}
	if _, err := s.opts.OpenFile("../escape"); err == nil {
		t.Fatal("a sibling name left the directory")
	}
	if _, err := s.opts.OpenFile("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing sibling: %v", err)
	}
}

func TestReaderTrackSelection(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 1, 0)}
	r := mustReader[int16](t, newRDScenario(s), media.WithTrack(2))
	if !s.opts.TrackSelected || s.opts.Track != 2 {
		t.Fatalf("options = %+v", s.opts)
	}
	_ = r

	s = &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 1, 0), errTracks: true}
	_, err := media.NewReader[int16](context.Background(), bytes.NewReader(newRDScenario(s)), media.WithTrack(1))
	if !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("error = %v", err)
	}
	_, err = media.NewReader[int16](context.Background(), bytes.NewReader([]byte("RDMD\x05")), media.WithTrack(2))
	if !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("sequencer error = %v", err)
	}
	r = mustReader[int16](t, []byte("RDMD\x05"), media.WithTrack(1))
	_ = r
	if got := rdLoadOptions.Load(); got == nil || !got.TrackSelected || got.Track != 1 {
		t.Fatalf("sequencer load options = %+v", got)
	}
}

func TestReaderOptionErrors(t *testing.T) {
	content := basic(8, nil)
	for name, option := range map[string]media.ReaderOption{
		"rate":   media.WithRateHz(0),
		"track":  media.WithTrack(-1),
		"stream": media.WithStream(-1),
		"icy":    media.WithICY(0, ""),
		"limit":  media.WithPacketLimit(-1),
		"open":   media.WithOpenFile(nil),
		"nil":    nil,
	} {
		if _, err := media.NewReader[int16](context.Background(), bytes.NewReader(content), option); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestReaderStreamSelection(t *testing.T) {
	// Stream 0 has no codec, stream 1 and 2 are audio tracks.
	undecodable := rdStream("")
	undecodable.Codec = ""
	one, two := rdStream(""), rdStream("")
	packets := slices.Concat(rdPackets(1, 4, 2, 0), rdPackets(2, 4, 2, 50))
	slices.SortStableFunc(packets, func(a, b media.Packet) int { return int(a.PTS - b.PTS) })
	build := func() []byte {
		return newRDScenario(&rdScenario{streams: []media.Stream{undecodable, one, two}, packets: slices.Clone(packets)})
	}
	got, err := readAll(t, mustReader[int16](t, build()))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "default is the first decodable", got, seq[int16](0, 8))

	got, err = readAll(t, mustReader[int16](t, build(), media.WithStream(2)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "WithStream(2)", got, seq[int16](50, 58))

	for _, index := range []int{0, 3} {
		_, err = media.NewReader[int16](context.Background(), bytes.NewReader(build()), media.WithStream(index))
		if !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("stream %d: %v", index, err)
		}
	}
	none := rdStream("")
	none.Codec = "rd-unregistered"
	_, err = media.NewReader[int16](context.Background(), bytes.NewReader(newRDScenario(&rdScenario{streams: []media.Stream{none}})))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("no decodable stream: %v", err)
	}
}

func TestReaderExplicitStreamIgnoresChainedLinks(t *testing.T) {
	second := rdStream("")
	packets := slices.Concat(rdPackets(0, 4, 2, 0), rdPackets(1, 4, 2, 100))
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: packets, grow: map[int][]media.Stream{2: {second}}}
	got, err := readAll(t, mustReader[int16](t, newRDScenario(s), media.WithStream(0)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "stays on stream 0", got, seq[int16](0, 8))
}

func TestReaderChainedStreamMustKeepFormat(t *testing.T) {
	second := rdStream("x2")
	packets := slices.Concat(rdPackets(0, 4, 2, 0), rdPackets(1, 4, 2, 0))
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: packets, grow: map[int][]media.Stream{2: {second}}}
	got, err := readAll(t, mustReader[int16](t, newRDScenario(s)))
	if !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("error = %v", err)
	}
	equal(t, "frames before the change", got, seq[int16](0, 8))
}

func TestReaderMetadata(t *testing.T) {
	// Stream tags beat file tags, in-band changes replace both, and a
	// demuxer behind a wrapper still reports.
	stream := rdStream("")
	stream.Metadata = tag.NewMetadata([]tag.SourceTag{
		{Namespace: "rd", Name: "TITLE", Values: []string{"stream"}, Key: tag.Title},
	}, nil)
	s := &rdScenario{
		streams: []media.Stream{stream},
		packets: rdPackets(0, 4, 4, 0),
		meta:    true,
		seek:    true,
		file: tag.NewMetadata([]tag.SourceTag{
			{Namespace: "rd", Name: "TITLE", Values: []string{"file"}, Key: tag.Title},
			{Namespace: "rd", Name: "ALBUM", Values: []string{"album"}, Key: tag.Album},
		}, nil),
		updates: map[int][]tag.Update{2: {{Metadata: titleMeta("live"), Exact: true}}},
	}
	r := mustReader[int16](t, newRDScenario(s))
	if r.Metadata().Title() != "stream" || r.Metadata().Album() != "album" {
		t.Fatalf("initial title %q album %q", r.Metadata().Title(), r.Metadata().Album())
	}
	buf := audio.Buffer[int16]{make([]int16, 4)}
	for range 2 {
		if _, err := r.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.TakeMetadataUpdates()) != 0 || r.Metadata().Title() != "stream" {
		t.Fatalf("update arrived early: %q", r.Metadata().Title())
	}
	if _, err := r.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	// The change belongs to the packet starting at frame 8, so it applies
	// once that packet's frames are delivered.
	updates := r.TakeMetadataUpdates()
	if len(updates) != 1 || updates[0].Frame != 8 || !updates[0].Exact || updates[0].Metadata.Title() != "live" {
		t.Fatalf("updates = %+v", updates)
	}
	if r.Metadata().Title() != "live" || r.Metadata().Album() != "album" {
		t.Fatalf("title %q album %q", r.Metadata().Title(), r.Metadata().Album())
	}
	if len(r.TakeMetadataUpdates()) != 0 {
		t.Fatal("updates were not drained")
	}

	// A seek replaces the snapshot and the queue.
	if err := r.(audio.FrameSeeker).SeekFrame(4); err != nil {
		t.Fatal(err)
	}
	if r.Metadata().Title() != "stream" {
		t.Fatalf("title after seek = %q", r.Metadata().Title())
	}
	updates = r.TakeMetadataUpdates()
	if len(updates) != 1 || updates[0].Frame != 4 {
		t.Fatalf("seek updates = %+v", updates)
	}
}

func icyBlock(text string) []byte {
	units := (len(text) + 15) / 16
	block := make([]byte, 1+units*16)
	block[0] = byte(units)
	copy(block[1:], text)
	return block
}

func TestReaderICY(t *testing.T) {
	header := newRDScenario(&rdScenario{
		streams: []media.Stream{rdStream("")},
		packets: func() []media.Packet {
			p := rdPackets(0, 4, 5, 0)
			for i := range p {
				p[i].Offset = int64(i) * 12
			}
			return p
		}(),
	})
	// 16 audio bytes per ICY record: titles sit at audio offsets 16 and 48.
	audioBytes := slices.Concat(header, make([]byte, 64-len(header)))
	var raw []byte
	raw = slices.Concat(raw, audioBytes[0:16], icyBlock("StreamTitle='Song A';"))
	raw = slices.Concat(raw, audioBytes[16:32], []byte{0})
	raw = slices.Concat(raw, audioBytes[32:48], icyBlock("StreamTitle='Song B';"))
	// The last title follows the last packet, so it takes effect at the end.
	raw = slices.Concat(raw, audioBytes[48:64], icyBlock("StreamTitle='Song C';"))

	r := mustReader[int16](t, raw, media.WithICY(16, "Radio"))
	if r.Metadata().First(tag.Station) != "Radio" || r.Metadata().First(tag.NowPlaying) != "" {
		t.Fatalf("initial metadata: station %q now %q", r.Metadata().First(tag.Station), r.Metadata().First(tag.NowPlaying))
	}
	var titles []string
	var frames []int64
	buf := audio.Buffer[int16]{make([]int16, 2)}
	for {
		_, err := r.ReadFrames(buf)
		for _, u := range r.TakeMetadataUpdates() {
			titles = append(titles, u.Metadata.First(tag.NowPlaying))
			frames = append(frames, u.Frame)
		}
		if err != nil {
			break
		}
	}
	// Packets sit 12 bytes apart: the first at or past byte 16 is packet 2
	// (starting at frame 8), and the first at or past byte 48 is packet 4
	// (frame 16). No packet follows byte 64, so Song C lands at the end, 20.
	if !slices.Equal(titles, []string{"Song A", "Song B", "Song C"}) || !slices.Equal(frames, []int64{8, 16, 20}) {
		t.Fatalf("titles %v at frames %v", titles, frames)
	}
	if r.Metadata().First(tag.Station) != "Radio" {
		t.Fatal("the station was lost")
	}
	if _, ok := r.(audio.FrameSeeker); ok {
		t.Fatal("an ICY stream cannot seek")
	}
}

func TestReaderResamples(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 100, 20, 0), seek: true}
	s.streams[0].Frames = 2000
	r := mustReader[float32](t, newRDScenario(s), media.WithRateHz(500))
	if r.PCMFormat().RateHz != 500 {
		t.Fatalf("rate = %d", r.PCMFormat().RateHz)
	}
	count, ok := r.(audio.FrameCounter).FrameCount()
	if !ok || count != 1000 {
		t.Fatalf("FrameCount = %d, %v", count, ok)
	}
	got, err := readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1000 {
		t.Fatalf("read %d frames, want 1000", len(got))
	}
	if err := r.(audio.FrameSeeker).SeekFrame(500); err != nil {
		t.Fatal(err)
	}
	got, err = readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 500 {
		t.Fatalf("read %d frames after the seek, want 500", len(got))
	}
	updates := r.TakeMetadataUpdates()
	if len(updates) == 0 || updates[0].Frame != 500 || !updates[0].Exact {
		t.Fatalf("updates = %+v", updates)
	}
	blocks, err := blocks(t, mustReader[float32](t, newRDScenario(&rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 100, 2, 0)}), media.WithRateHz(2000)))
	if err != nil || len(blocks) != 400 {
		t.Fatalf("upsampled %d frames, %v", len(blocks), err)
	}
}

func TestReaderSequencer(t *testing.T) {
	read := func(t *testing.T, content string, o ...media.ReaderOption) (media.Reader[int16], []int16) {
		t.Helper()
		r := mustReader[int16](t, []byte(content), o...)
		got, err := readAll(t, r)
		if err != nil {
			t.Fatal(err)
		}
		return r, got
	}
	r, got := read(t, "RDMD\x00")
	if r.PCMFormat().RateHz != 48000 || len(got) != rdModuleFrames {
		t.Fatalf("default: rate %d, %d frames", r.PCMFormat().RateHz, len(got))
	}
	equal(t, "ramp", got[:5], seq[int16](0, 5))
	if r.Metadata().Title() != "module" {
		t.Fatalf("title = %q", r.Metadata().Title())
	}
	if n, ok := r.(audio.FrameCounter).FrameCount(); !ok || n != rdModuleFrames {
		t.Fatalf("FrameCount = %d, %v", n, ok)
	}

	// The renderer honors the requested rate.
	r, got = read(t, "RDMD\x00", media.WithRateHz(24000))
	if r.PCMFormat().RateHz != 24000 || len(got) != rdModuleFrames/2 {
		t.Fatalf("24 kHz: rate %d, %d frames", r.PCMFormat().RateHz, len(got))
	}

	// This renderer only produces 24 kHz, so the reader resamples.
	r, got = read(t, "RDMD\xf0", media.WithRateHz(12000))
	if r.PCMFormat().RateHz != 12000 || len(got) != rdModuleFrames/4 {
		t.Fatalf("resampled: rate %d, %d frames", r.PCMFormat().RateHz, len(got))
	}
	if n, ok := r.(audio.FrameCounter).FrameCount(); !ok || n != rdModuleFrames/4 {
		t.Fatalf("resampled FrameCount = %d, %v", n, ok)
	}

	// Seeking passes through to the rendered source.
	r = mustReader[int16](t, []byte("RDMD\x00"))
	if err := r.(audio.FrameSeeker).SeekFrame(100); err != nil {
		t.Fatal(err)
	}
	b, err := r.NextBlock()
	if err != nil || b[0][0] != 100 {
		t.Fatalf("after seek: %v, %v", b, err)
	}
	updates := r.TakeMetadataUpdates()
	if len(updates) != 1 || updates[0].Frame != 100 {
		t.Fatalf("updates = %+v", updates)
	}
	if _, err := r.NextBlock(); err != io.EOF {
		t.Fatalf("after the last block: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.NextBlock(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after Close: %v", err)
	}

	// Cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	r2, err := media.NewReader[int16](ctx, bytes.NewReader([]byte("RDMD\x00")))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := r2.NextBlock(); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled NextBlock = %v", err)
	}
}

func dsdScenario(seek bool) *rdScenario {
	dsd := media.Stream{
		Codec:    "dsd",
		NativeID: "DSD",
		DSD:      &media.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout, SampleCount: 80},
		TimeBase: 2822400,
		Frames:   80,
	}
	packets := rdPackets(0, 4, 1, 0)
	for i := range 3 {
		data := make([]byte, 8)
		for k := range data {
			data[k] = byte(i*8 + k)
		}
		packets = append(packets, media.Packet{Stream: 1, Data: data, PTS: int64(i) * 32, Duration: 32, End: media.NoTime, Sync: true, Offset: -1})
	}
	return &rdScenario{streams: []media.Stream{rdStream(""), dsd}, packets: packets, seek: seek}
}

func TestNewDSDSource(t *testing.T) {
	open := func(s *rdScenario) media.Demuxer {
		d, err := newRDDemuxer(s, media.Input{Reader: bytes.NewReader(nil), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	s := dsdScenario(true)
	src, err := media.NewDSDSource(open(s), 1)
	if err != nil {
		t.Fatal(err)
	}
	format := src.DSDFormat()
	if format.RateHz != 2822400 || len(format.Layout) != 2 || format.SampleCount != 80 {
		t.Fatalf("format = %+v", format)
	}
	// 80 bits is 10 bytes per channel, so the third packet is cut short.
	data, err := io.ReadAll(src)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 20)
	for i := range want {
		want[i] = byte(i)
	}
	if !bytes.Equal(data, want) {
		t.Fatalf("data = %v", data)
	}

	seeker, ok := src.(io.Seeker)
	if !ok {
		t.Fatal("a seekable demuxer gives a seekable source")
	}
	for _, c := range []struct {
		offset int64
		whence int
		from   int
	}{{10, io.SeekStart, 10}, {-4, io.SeekEnd, 16}, {-2, io.SeekCurrent, 18}, {0, io.SeekStart, 0}} {
		pos, err := seeker.Seek(c.offset, c.whence)
		if err != nil || pos != int64(c.from) {
			t.Fatalf("Seek(%d, %d) = %d, %v", c.offset, c.whence, pos, err)
		}
		data, err := io.ReadAll(src)
		if err != nil || !bytes.Equal(data, want[c.from:]) {
			t.Fatalf("after Seek(%d, %d): %v, %v", c.offset, c.whence, data, err)
		}
	}
	if _, err := seeker.Seek(3, io.SeekStart); err == nil {
		t.Fatal("an offset inside a channel group is accepted")
	}
	if _, err := seeker.Seek(22, io.SeekStart); err == nil {
		t.Fatal("seek beyond the end succeeded")
	}
	if err := src.Close(); err != nil || s.closed != 1 {
		t.Fatalf("close: %v, closed %d", err, s.closed)
	}

	plain, err := media.NewDSDSource(open(dsdScenario(false)), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plain.(io.Seeker); ok {
		t.Fatal("a source over a forward-only demuxer seeks")
	}
	if _, err := media.NewDSDSource(open(dsdScenario(false)), 0); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("PCM stream: %v", err)
	}
	if _, err := media.NewDSDSource(open(dsdScenario(false)), 5); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("missing stream: %v", err)
	}
}
