package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// pkContainer is a fake container that reads only the head of its input and
// then reads the offsets a test registered through ReadAt. The file is
// "PKHD", one scenario byte and anything else.
type pkContainer struct{}

var (
	pkMu      sync.Mutex
	pkOffsets = map[byte][]int64{}
)

func (pkContainer) Name() string         { return "pk-head" }
func (pkContainer) Extensions() []string { return []string{".pkhd"} }

func (pkContainer) Probe(_ context.Context, r io.ReaderAt, _ int64) (bool, error) {
	var head [4]byte
	if n, _ := r.ReadAt(head[:], 0); n < 4 {
		return false, nil
	}
	return string(head[:]) == "PKHD", nil
}

func (pkContainer) NewDemuxer(_ context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var head [5]byte
	if _, err := io.ReadFull(in.Reader, head[:]); err != nil {
		return nil, err
	}
	pkMu.Lock()
	offsets := pkOffsets[head[4]]
	pkMu.Unlock()
	var small [10]byte
	for _, off := range offsets {
		if _, err := in.At.ReadAt(small[:], off); err != nil {
			return nil, err
		}
	}
	return newRDDemuxer(rdLookup(head[4]), media.Input{Reader: bytes.NewReader(nil), Size: -1}, o)
}

func init() {
	// The deep container registers first, and still probes last.
	media.RegisterContainer(deepContainer{})
	media.RegisterContainer(pkContainer{})
}

// deepContainer is a DeepProber that never matches and counts its probes.
type deepContainer struct{}

var deepProbes atomic.Int64

func (deepContainer) Name() string         { return "deep-test" }
func (deepContainer) Extensions() []string { return nil }
func (deepContainer) ProbesDeep() bool     { return true }
func (deepContainer) Probe(context.Context, io.ReaderAt, int64) (bool, error) {
	deepProbes.Add(1)
	return false, nil
}
func (deepContainer) NewDemuxer(context.Context, media.Input, media.DemuxOptions) (media.Demuxer, error) {
	return nil, media.ErrUnsupported
}

// pkFile returns a PKHD file of size bytes whose demuxer reads offsets.
func pkFile(size int, offsets ...int64) []byte {
	s := &rdScenario{streams: []media.Stream{rdStream("")}}
	id := newRDScenario(s)[4]
	pkMu.Lock()
	pkOffsets[id] = offsets
	pkMu.Unlock()
	b := make([]byte, size)
	copy(b, "PKHD")
	b[4] = id
	return b
}

// countAt counts the bytes and calls of ReadAt on a seekable input.
type countAt struct {
	*bytes.Reader
	bytes atomic.Int64
	calls atomic.Int64
}

func (c *countAt) ReadAt(p []byte, off int64) (int, error) {
	c.calls.Add(1)
	n, err := c.Reader.ReadAt(p, off)
	c.bytes.Add(int64(n))
	return n, err
}

// countReader counts the bytes of a forward-only input.
type countReader struct {
	r     io.Reader
	bytes int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes += int64(n)
	return n, err
}

// rdFile returns an RDFK file padded to size bytes. The fake demuxer reads
// all of it.
func rdFile(s *rdScenario, size int) []byte {
	return append(newRDScenario(s), make([]byte, size-5)...)
}

func TestProbeReadLimitSeekable(t *testing.T) {
	const limit = 5000
	content := rdFile(&rdScenario{streams: []media.Stream{rdStream("")}}, 100000)
	in := &countAt{Reader: bytes.NewReader(content)}
	_, err := media.Probe(context.Background(), in, media.WithReadLimit(limit))
	if !errors.Is(err, media.ErrReadLimit) {
		t.Fatalf("err = %v, want ErrReadLimit", err)
	}
	if got := in.bytes.Load(); got > limit {
		t.Fatalf("read %d bytes, limit %d", got, limit)
	}

}

func TestProbeReadLimitForwardOnly(t *testing.T) {
	const limit = 5000
	content := rdFile(&rdScenario{streams: []media.Stream{rdStream("")}}, 200000)
	in := &countReader{r: bytes.NewReader(content)}
	_, err := media.Probe(context.Background(), in, media.WithReadLimit(limit))
	if !errors.Is(err, media.ErrReadLimit) {
		t.Fatalf("err = %v, want ErrReadLimit", err)
	}
	if in.bytes > limit {
		t.Fatalf("read %d bytes, limit %d", in.bytes, limit)
	}

	// A container that needs only the head succeeds under 64 KiB, and the
	// prefix buffer does not read past the limit.
	head := pkFile(200000)
	in = &countReader{r: bytes.NewReader(head)}
	info, err := media.Probe(context.Background(), in, media.WithReadLimit(1000))
	if err != nil {
		t.Fatalf("head-only container under the limit: %v", err)
	}
	if info.Container != "pk-head" {
		t.Fatalf("container = %q", info.Container)
	}
	if in.bytes > 1000 {
		t.Fatalf("read %d bytes, limit 1000", in.bytes)
	}
}

func TestProbeReaderForwardOnly(t *testing.T) {
	ctx := context.Background()
	content := rdFile(&rdScenario{streams: []media.Stream{rdStream("")}}, 150000)
	for i := 5; i < len(content); i++ {
		content[i] = byte(i * 7)
	}
	info, r, err := media.ProbeReader(ctx, struct{ io.Reader }{bytes.NewReader(content)})
	if err != nil || info.Container != "rd-fake" {
		t.Fatalf("info = %+v, err = %v", info, err)
	}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("replay differs: %d bytes of %d, err = %v", len(got), len(content), err)
	}

	// Unsupported input still returns the whole input.
	junk := bytes.Repeat([]byte("not a media file "), 10000)
	_, r, err = media.ProbeReader(ctx, struct{ io.Reader }{bytes.NewReader(junk)})
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if r == nil {
		t.Fatal("reader is nil after a failed probe")
	}
	got, err = io.ReadAll(r)
	if err != nil || !bytes.Equal(got, junk) {
		t.Fatalf("replay after failure differs: %d bytes of %d, err = %v", len(got), len(junk), err)
	}

	// A read limit leaves the rest of the input unread, so nothing is lost.
	_, r, err = media.ProbeReader(ctx, struct{ io.Reader }{bytes.NewReader(content)}, media.WithReadLimit(1000))
	if !errors.Is(err, media.ErrReadLimit) {
		t.Fatalf("err = %v, want ErrReadLimit", err)
	}
	got, err = io.ReadAll(r)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("replay after the limit differs: %d bytes of %d, err = %v", len(got), len(content), err)
	}
}

func TestProbeReaderSeekable(t *testing.T) {
	content := rdFile(&rdScenario{streams: []media.Stream{rdStream("")}}, 3000)
	src := bytes.NewReader(append([]byte("abc"), content...))
	if _, err := src.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	info, r, err := media.ProbeReader(context.Background(), src)
	if err != nil || info.Container != "rd-fake" {
		t.Fatalf("info = %+v, err = %v", info, err)
	}
	if r != io.Reader(src) {
		t.Fatal("reader is not the input")
	}
	if pos, _ := src.Seek(0, io.SeekCurrent); pos != 3 {
		t.Fatalf("position = %d, want 3", pos)
	}
}

func TestProbeOptionsReachDemuxer(t *testing.T) {
	s := &rdScenario{streams: []media.Stream{rdStream("")}}
	content := newRDScenario(s)
	if _, err := media.Probe(context.Background(), bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	if s.opts.Metadata != media.MetadataAll || s.opts.NoFullScan {
		t.Fatalf("default options = %+v", s.opts)
	}
	_, err := media.Probe(context.Background(), bytes.NewReader(content),
		media.WithMetadataMode(media.MetadataTextOnly), media.WithoutFullScan())
	if err != nil {
		t.Fatal(err)
	}
	if s.opts.Metadata != media.MetadataTextOnly || !s.opts.NoFullScan {
		t.Fatalf("options = %+v", s.opts)
	}
}

// Probe reports the lengths the demuxer gives and never measures a stream,
// so its cost stays bounded by what the container reads to open.
func TestProbeDoesNotMeasure(t *testing.T) {
	var calls atomic.Int64
	s := &rdScenario{
		streams: []media.Stream{rdStream(""), rdStream("")},
		counter: func(stream int) (int64, bool) {
			calls.Add(1)
			return int64(100 + stream), true
		},
	}
	s.streams[1].Frames, s.streams[1].FramesEstimated = 7, true
	content := newRDScenario(s)

	for _, options := range [][]media.ReaderOption{nil, {media.WithoutFullScan()}} {
		info, err := media.Probe(context.Background(), bytes.NewReader(content), options...)
		if err != nil {
			t.Fatal(err)
		}
		if info.Streams[0].Frames != media.NoTime {
			t.Fatalf("stream 0 = %+v, want no length", info.Streams[0])
		}
		if info.Streams[1].Frames != 7 || !info.Streams[1].FramesEstimated {
			t.Fatalf("stream 1 = %+v, an estimate stays an estimate", info.Streams[1])
		}
		if calls.Load() != 0 {
			t.Fatalf("StreamLength called %d times, want 0", calls.Load())
		}
	}
}

func TestProbeReadCache(t *testing.T) {
	// A hundred 10-byte reads inside the head, and the signature probes of
	// every registered container, take one read of the first 64 KiB.
	var offsets []int64
	for i := range 100 {
		offsets = append(offsets, int64(i*100))
	}
	in := &countAt{Reader: bytes.NewReader(pkFile(40000, offsets...))}
	if _, err := media.Probe(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got, bytes := in.calls.Load(), in.bytes.Load(); got != 1 || bytes != 40000 {
		t.Fatalf("%d reads of %d bytes, want 1 of 40000", got, bytes)
	}

	// Past the head a miss reads 16 KiB. Four ranges are kept: the fifth
	// and sixth distant reads evict the head and the first, so the head is
	// read again.
	in = &countAt{Reader: bytes.NewReader(pkFile(200000, 0, 70000, 90000, 110000, 130000, 150000, 0))}
	if _, err := media.Probe(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got := in.calls.Load(); got != 7 {
		t.Fatalf("%d reads of the input, want 7", got)
	}

	// A read near the end of the input is clipped to its size.
	in = &countAt{Reader: bytes.NewReader(pkFile(100000, 99980, 99985))}
	if _, err := media.Probe(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got, bytes := in.calls.Load(), in.bytes.Load(); got != 2 || bytes != 65536+100000-99980 {
		t.Fatalf("%d reads of %d bytes, want 2 of %d", got, bytes, 65536+100000-99980)
	}
}

// A DeepProber is tried after every other container and sequencer, so an
// input another format recognizes never reaches it.
func TestDeepProberRunsLast(t *testing.T) {
	deepProbes.Store(0)
	if _, err := media.Probe(context.Background(), bytes.NewReader(pkFile(1000))); err != nil {
		t.Fatal(err)
	}
	if n := deepProbes.Load(); n != 0 {
		t.Fatalf("deep probe ran %d times for a recognized input", n)
	}
	if _, err := media.Probe(context.Background(), bytes.NewReader(bytes.Repeat([]byte{0x5a}, 1000))); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("unknown input: %v", err)
	}
	if n := deepProbes.Load(); n != 1 {
		t.Fatalf("deep probe ran %d times for an unknown input, want 1", n)
	}
}
