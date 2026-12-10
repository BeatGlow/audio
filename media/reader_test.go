package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

func equal[T comparable](t *testing.T, name string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n got %v\nwant %v", name, got, want)
	}
}

func basic(frames int, mutate func(*rdScenario)) []byte {
	s := &rdScenario{
		streams: []media.Stream{rdStream("")},
		packets: rdPackets(0, 4, frames/4, 0),
	}
	s.streams[0].Frames = int64(frames)
	if mutate != nil {
		mutate(s)
	}
	return newRDScenario(s)
}

func TestReaderReadsAllFrames(t *testing.T) {
	content := basic(32, nil)
	r := mustReader[int16](t, content)
	format := r.PCMFormat()
	if format.RateHz != 1000 || format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		t.Fatalf("format = %+v", format)
	}
	got, err := readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "ReadFrames", got, seq[int16](0, 32))
	if _, err := r.NextBlock(); err != io.EOF {
		t.Fatalf("after the end: %v", err)
	}

	got, err = blocks(t, mustReader[int16](t, basic(32, nil)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "NextBlock", got, seq[int16](0, 32))
}

func TestReaderConvertsSampleTypes(t *testing.T) {
	content := basic(8, nil)
	got, err := readAll(t, mustReader[float32](t, content))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 || got[1] != 1.0/32768 {
		t.Fatalf("float32 = %v", got)
	}
	// A wider integer type keeps the native 16 valid bits.
	r := mustReader[int32](t, basic(8, nil))
	if enc := r.PCMFormat().Encoding; enc != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		t.Fatalf("int32 encoding = %+v", enc)
	}
	// A decoder that emits floats converts to integers.
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	s.streams[0].Codec = rdFloatCodec
	ints, err := readAll(t, mustReader[int16](t, newRDScenario(s)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "float to int16", ints, seq[int16](0, 8))
}

func TestReaderMultipleBlocksPerPacket(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("split,stereo")}, packets: rdPackets(0, 5, 3, 0)}
	r := mustReader[int16](t, newRDScenario(s))
	if got := len(r.PCMFormat().Layout); got != 2 {
		t.Fatalf("channels = %d", got)
	}
	got, err := blocks(t, r)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "split blocks", got, seq[int16](0, 15))
}

func TestReaderPreSkipTrimsAndFrames(t *testing.T) {
	// PreSkip drops the stream start. TrimEnd spreads over the last two
	// packets, and Frames, not the packets, sets the end.
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 6, 0)}
	s.streams[0].PreSkip = 6
	s.streams[0].Frames = 24 - 6 - 5
	s.packets[4].TrimEnd = 4
	s.packets[5].TrimEnd = 1
	r := mustReader[int16](t, newRDScenario(s))
	got, err := readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	// Packet 4 loses all of its frames, packet 5 loses its last one.
	equal(t, "pre-skip and trim end", got, slices.Concat(seq[int16](6, 16), seq[int16](20, 23)))
	n, known := r.(audio.FrameCounter).FrameCount()
	if !known || n != 13 {
		t.Fatalf("FrameCount = %d, %v", n, known)
	}
}

func TestReaderTrimStartSpansPackets(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 4, 0)}
	s.packets[0].TrimStart = 4
	s.packets[1].TrimStart = 3
	r := mustReader[int16](t, newRDScenario(s))
	got, err := readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "trim start", got, seq[int16](7, 16))
	if _, ok := r.(audio.FrameCounter); ok {
		t.Fatal("a stream of unknown length reports a count")
	}
}

func TestReaderFramesLimitAndShortStream(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 4, 0)}
	s.streams[0].Frames = 10
	got, err := readAll(t, mustReader[int16](t, newRDScenario(s)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "cut at Frames", got, seq[int16](0, 10))

	s = &rdScenario{streams: []media.Stream{rdStream("")}, packets: rdPackets(0, 4, 2, 0)}
	s.streams[0].Frames = 12
	got, err = readAll(t, mustReader[int16](t, newRDScenario(s)))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short stream error = %v", err)
	}
	equal(t, "frames before the error", got, seq[int16](0, 8))
}

func TestReaderFlushesAtTheEnd(t *testing.T) {
	// A decoder that trails by a packet only emits the last one on Flush.
	s := &rdScenario{streams: []media.Stream{rdStream("lag")}, packets: rdPackets(0, 4, 5, 0)}
	s.streams[0].Frames = 20
	r := mustReader[int16](t, newRDScenario(s))
	got, err := blocks(t, r)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "flushed", got, seq[int16](0, 20))
}

func TestReaderConvertsThenTrimsAtDecoderRate(t *testing.T) {
	// The decoder doubles the rate, as HE-AAC does, so ticks of the 1000 Hz
	// TimeBase become frames at 2000 Hz.
	s := &rdScenario{streams: []media.Stream{rdStream("x2")}, packets: rdPackets(0, 4, 4, 0), seek: true}
	s.streams[0].PreSkip = 3 // 6 frames
	s.streams[0].Frames = 10 // 20 frames
	s.packets[1].TrimStart = 1
	r := mustReader[int16](t, newRDScenario(s))
	if rate := r.PCMFormat().RateHz; rate != 2000 {
		t.Fatalf("rate = %d", rate)
	}
	got, err := readAll(t, r)
	if err != nil {
		t.Fatal(err)
	}
	// Decoded samples are doubled: 0 0 1 1 2 2 ... Packet 1 loses one tick
	// (two frames) at its start; the first 6 frames fall to PreSkip.
	var want []int16
	for _, v := range seq[int16](0, 16) {
		want = append(want, v, v)
	}
	want = slices.Concat(want[6:8], want[8+2:])
	want = want[:20]
	equal(t, "doubled", got, want)
	n, _ := r.(audio.FrameCounter).FrameCount()
	if n != 20 {
		t.Fatalf("FrameCount = %d, want 20 frames", n)
	}
	d, _ := r.(audio.DurationSource).Duration()
	if d != 10*time.Millisecond {
		t.Fatalf("Duration = %v", d)
	}
}

func TestReaderSeek(t *testing.T) {
	// Every other packet is a sync point, and the decoder wants pre-roll.
	build := func(config string, mutate func(*rdScenario)) (*rdScenario, []byte) {
		s := &rdScenario{streams: []media.Stream{rdStream(config)}, packets: rdPackets(0, 4, 10, 0), seek: true}
		for i := range s.packets {
			s.packets[i].Sync = i%2 == 0
		}
		s.streams[0].Frames = 40
		if mutate != nil {
			mutate(s)
		}
		return s, newRDScenario(s)
	}
	t.Run("exact", func(t *testing.T) {
		s, content := build("", nil)
		r := mustReader[int16](t, content)
		seeker, ok := r.(audio.FrameSeeker)
		if !ok {
			t.Fatal("no FrameSeeker")
		}
		first := make([]int16, 3)
		if _, err := r.ReadFrames(audio.Buffer[int16]{first}); err != nil {
			t.Fatal(err)
		}
		if err := seeker.SeekFrame(21); err != nil {
			t.Fatal(err)
		}
		// The sync point at or before 21 is packet 4 (tick 16), and the
		// reader discards from there to 21.
		got, err := readAll(t, r)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, "after seek", got, seq[int16](21, 40))
		if !slices.Equal(s.seeks, []int64{21}) {
			t.Fatalf("seek requests = %v", s.seeks)
		}
		if err := seeker.SeekFrame(0); err != nil {
			t.Fatal(err)
		}
		got, _ = readAll(t, r)
		equal(t, "back to the start", got, seq[int16](0, 40))
	})
	t.Run("pre-roll and skip", func(t *testing.T) {
		s, content := build("lag,preroll=6", func(s *rdScenario) { s.streams[0].PreSkip = 2; s.streams[0].Frames = 38 })
		r := mustReader[int16](t, content)
		if err := r.(audio.FrameSeeker).SeekFrame(20); err != nil {
			t.Fatal(err)
		}
		// Presented 20 is decoded 22. Pre-roll asks for tick 16.
		if !slices.Equal(s.seeks, []int64{16}) {
			t.Fatalf("seek requests = %v", s.seeks)
		}
		got, err := readAll(t, r)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, "after seek", got, seq[int16](22, 40))
		// The decoder was reset once by the seek.
		if rdPCM.made[len(rdPCM.made)-1].resets != 1 {
			t.Fatal("decoder was not reset")
		}
	})
	t.Run("count and bounds", func(t *testing.T) {
		_, content := build("", nil)
		r := mustReader[int16](t, content)
		seeker := r.(audio.FrameSeeker)
		if err := seeker.SeekFrame(41); err == nil {
			t.Fatal("seek beyond the end succeeded")
		}
		if err := seeker.SeekFrame(-1); err == nil {
			t.Fatal("negative seek succeeded")
		}
		if err := seeker.SeekFrame(40); err != nil {
			t.Fatal(err)
		}
		if _, err := r.NextBlock(); err != io.EOF {
			t.Fatalf("at the end: %v", err)
		}
	})
	t.Run("updates", func(t *testing.T) {
		_, content := build("", nil)
		r := mustReader[int16](t, content)
		if err := r.(audio.FrameSeeker).SeekFrame(8); err != nil {
			t.Fatal(err)
		}
		updates := r.TakeMetadataUpdates()
		if len(updates) != 1 || updates[0].Frame != 8 || !updates[0].Exact {
			t.Fatalf("updates = %+v", updates)
		}
	})
	t.Run("not offered without a seeker", func(t *testing.T) {
		r := mustReader[int16](t, basic(8, nil))
		if _, ok := r.(audio.FrameSeeker); ok {
			t.Fatal("reader seeks over a demuxer that cannot")
		}
	})
}

func TestReaderFindsCapabilitiesThroughWrappers(t *testing.T) {
	counter := func(int) (int64, bool) { return 16, true }
	for _, direct := range []bool{false, true} {
		s := &rdScenario{
			streams: []media.Stream{rdStream("")},
			packets: rdPackets(0, 4, 4, 0),
			seek:    true,
			counter: counter,
			meta:    true,
			direct:  direct,
		}
		r := mustReader[int16](t, newRDScenario(s))
		if _, ok := r.(audio.FrameSeeker); !ok {
			t.Fatalf("direct=%v: no seeker", direct)
		}
		if n, ok := r.(audio.FrameCounter).FrameCount(); !ok || n != 16 {
			t.Fatalf("direct=%v: count = %d, %v", direct, n, ok)
		}
		if err := r.(audio.FrameSeeker).SeekFrame(9); err != nil {
			t.Fatal(err)
		}
		got, _ := readAll(t, r)
		equal(t, "wrapped seek", got, seq[int16](9, 16))
	}
}

func TestReaderInputAccess(t *testing.T) {
	content := basic(8, nil)
	s := rdLookup(content[4])

	t.Run("seekable", func(t *testing.T) {
		r, err := media.NewReader[int16](context.Background(), bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if s.input.At == nil || s.input.Size != int64(len(content)) || !s.input.RandomAccess() {
			t.Fatalf("input = %+v", s.input)
		}
		if _, ok := s.input.Reader.(io.Seeker); !ok {
			t.Fatal("the input lost io.Seeker")
		}
		if _, ok := s.input.Reader.(io.ReaderAt); !ok {
			t.Fatal("the input lost io.ReaderAt")
		}
	})
	t.Run("seeker without ReadAt", func(t *testing.T) {
		src := struct{ io.ReadSeeker }{bytes.NewReader(content)}
		r, err := media.NewReader[int16](context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if !s.input.RandomAccess() {
			t.Fatalf("input = %+v", s.input)
		}
		var b [2]byte
		if _, err := s.input.At.ReadAt(b[:], 1); err != nil || string(b[:]) != "DF" {
			t.Fatalf("ReadAt = %q, %v", b, err)
		}
	})
	t.Run("starts at the current position", func(t *testing.T) {
		src := bytes.NewReader(append([]byte("junk"), content...))
		_, _ = src.Seek(4, io.SeekStart)
		r, err := media.NewReader[int16](context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if s.input.Size != int64(len(content)) {
			t.Fatalf("size = %d", s.input.Size)
		}
	})
	t.Run("forward only", func(t *testing.T) {
		r, err := media.NewReader[int16](context.Background(), struct{ io.Reader }{bytes.NewReader(content)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if s.input.At != nil || s.input.Size != -1 || s.input.RandomAccess() {
			t.Fatalf("input = %+v", s.input)
		}
		got, err := readAll(t, r)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, "forward only", got, seq[int16](0, 8))
	})
	t.Run("a long forward-only input keeps its tail", func(t *testing.T) {
		long := append(slices.Clone(content), make([]byte, 200<<10)...)
		r, err := media.NewReader[int16](context.Background(), struct{ io.Reader }{bytes.NewReader(long)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if s.input.At != nil {
			t.Fatal("forward-only input has random access")
		}
		got, _ := readAll(t, r)
		equal(t, "long", got, seq[int16](0, 8))
	})
}

func TestReaderCancellation(t *testing.T) {
	content := basic(32, nil)
	s := rdLookup(content[4])
	ctx, cancel := context.WithCancel(context.Background())
	r, err := media.NewReader[int16](ctx, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := r.NextBlock(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := r.NextBlock(); !errors.Is(err, context.Canceled) {
		t.Fatalf("NextBlock after cancel = %v", err)
	}
	if _, err := r.ReadFrames(audio.Buffer[int16]{make([]int16, 4)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadFrames after cancel = %v", err)
	}
	// The input the demuxer holds checks the context too, and still seeks.
	var b [1]byte
	if _, err := s.input.Reader.(io.Seeker).Seek(0, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if _, err := s.input.Read(b[:]); !errors.Is(err, context.Canceled) {
		t.Fatalf("Read after cancel = %v", err)
	}
	if _, err := s.input.At.ReadAt(b[:], 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadAt after cancel = %v", err)
	}

	if _, err := media.NewReader[int16](ctx, bytes.NewReader(content)); !errors.Is(err, context.Canceled) {
		t.Fatalf("NewReader with a canceled context = %v", err)
	}
	//lint:ignore SA1012 the nil context is the point of the test.
	if _, err := media.NewReader[int16](nil, bytes.NewReader(content)); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Fatalf("NewReader(nil) = %v", err)
	}
}

func TestReaderCloseLeavesInputOpen(t *testing.T) {
	content := basic(8, nil)
	s := rdLookup(content[4])
	dec := len(rdPCM.made)
	r, err := media.NewReader[int16](context.Background(), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if s.closed != 1 || rdPCM.made[dec].closed != 1 {
		t.Fatalf("closed demuxer %d times, decoder %d", s.closed, rdPCM.made[dec].closed)
	}
	if _, err := r.NextBlock(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("NextBlock after Close = %v", err)
	}
}

func TestReaderChainedStreams(t *testing.T) {
	// A second link starts at packet 3 and brings its own stream, with a
	// pre-skip and a length.
	second := rdStream("")
	second.PreSkip = 2
	second.Frames = 8
	meta := tag.NewMetadata([]tag.SourceTag{{Namespace: "rd", Name: "TITLE", Values: []string{"link two"}, Key: tag.Title}}, nil)
	second.Metadata = meta
	first := rdStream("lag")
	// Each link counts its own time from zero.
	linkTwo := rdPackets(1, 4, 3, 100)
	for i := range linkTwo {
		linkTwo[i].PTS -= 100
	}
	packets := slices.Concat(rdPackets(0, 4, 3, 0), linkTwo)
	s := &rdScenario{
		streams: []media.Stream{first},
		packets: packets,
		grow:    map[int][]media.Stream{3: {second}},
	}
	r := mustReader[int16](t, newRDScenario(s))
	var got []int16
	var titles []string
	for {
		b, err := r.NextBlock()
		if len(b) > 0 {
			got = append(got, b[0]...)
		}
		for _, u := range r.TakeMetadataUpdates() {
			titles = append(titles, u.Metadata.Title())
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	want := slices.Concat(seq[int16](0, 12), seq[int16](102, 110))
	equal(t, "chained", got, want)
	if !slices.Equal(titles, []string{"link two"}) {
		t.Fatalf("titles = %v", titles)
	}
	if r.Metadata().Title() != "link two" {
		t.Fatalf("Metadata title = %q", r.Metadata().Title())
	}
}
