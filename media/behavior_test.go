package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3"
)

func init() {
	media.RegisterContainer(cutContainer{})
	media.RegisterContainer(seekOnlyContainer{})
}

// cutContainer recognizes "CUTF". It reports an input that ends inside its
// eight-byte header as truncated.
type cutContainer struct{}

func (cutContainer) Name() string         { return "cut-fake" }
func (cutContainer) Extensions() []string { return nil }

func (cutContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	if !media.CutShort(r, size, "CUTF") {
		return false, nil
	}
	if size < 8 {
		return false, io.ErrUnexpectedEOF
	}
	return false, nil
}

func (cutContainer) NewDemuxer(context.Context, media.Input, media.DemuxOptions) (media.Demuxer, error) {
	return nil, media.ErrUnsupported
}

func TestTruncatedHeaderIsUnexpectedEOF(t *testing.T) {
	ctx := context.Background()
	for _, content := range []string{"CUTF", "CUT", "C", "CUTF123"} {
		_, err := media.NewReader[int16](ctx, bytes.NewReader([]byte(content)))
		if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, media.ErrUnsupported) {
			t.Errorf("NewReader(%q) = %v, want an unexpected EOF only", content, err)
		}
	}
	// A header that is complete and not valid is another format's business.
	if _, err := media.NewReader[int16](ctx, bytes.NewReader([]byte("CUTF1234"))); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("a complete header: %v", err)
	}
	// Input that is too short for any signature is cut short as well.
	for _, content := range []string{"x", "xy", "xyz"} {
		if _, err := media.NewReader[int16](ctx, bytes.NewReader([]byte(content))); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("NewReader(%q) = %v", content, err)
		}
	}
	// A format whose signature matches in full still wins over the report.
	if _, err := media.NewReader[int16](ctx, bytes.NewReader(basic(8, nil))); err != nil {
		t.Errorf("a valid file: %v", err)
	}
	if _, err := media.NewReader[int16](ctx, bytes.NewReader(nil)); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("empty input: %v", err)
	}
	if _, err := media.Probe(ctx, bytes.NewReader([]byte("CUT"))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Probe(CUT) = %v", err)
	}
	for _, content := range []string{"", "C"} {
		if _, err := media.Probe(ctx, bytes.NewReader([]byte(content))); !errors.Is(err, io.EOF) {
			t.Errorf("Probe(%q) = %v, want EOF", content, err)
		}
	}
}

// leadingTitleTag builds an ID3v2.4 tag with one title frame.
func leadingTitleTag(title string) []byte {
	syncsafe := func(n int) []byte {
		return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	}
	frame := append([]byte("TIT2"), syncsafe(len(title)+1)...)
	frame = append(frame, 0, 0, 3)
	frame = append(frame, title...)
	return append(append([]byte("ID3\x04\x00\x00"), syncsafe(len(frame))...), frame...)
}

func TestSequencerBehindLeadingTag(t *testing.T) {
	content := append(leadingTitleTag("lead"), "RDMD\x00"...)
	ctx := context.Background()
	for _, forward := range []bool{false, true} {
		var in io.Reader = bytes.NewReader(content)
		if forward {
			in = struct{ io.Reader }{in}
		}
		info, err := media.Probe(ctx, in)
		if err != nil {
			t.Fatalf("forward=%v: Probe: %v", forward, err)
		}
		if info.Container != "rd-module" || len(info.Streams) != 1 {
			t.Fatalf("forward=%v: info = %+v", forward, info)
		}
		var titles []string
		for _, f := range info.Metadata.SourceTags() {
			titles = append(titles, f.Namespace+":"+f.Values[0])
		}
		if len(titles) != 2 || titles[0] != "rd:module" || titles[1] != "id3:lead" {
			t.Fatalf("forward=%v: tags = %v", forward, titles)
		}
	}
	r := mustReader[int16](t, content)
	got, err := readAll(t, r)
	if err != nil || len(got) != rdModuleFrames {
		t.Fatalf("read %d frames, %v", len(got), err)
	}
	if r.Metadata().Title() != "module" || len(r.Metadata().SourceTags()) != 2 {
		t.Fatalf("metadata = %+v", r.Metadata().SourceTags())
	}
	if _, err := media.NewReader[int16](ctx, bytes.NewReader(content), media.WithTrack(1)); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection: %v", err)
	}
}

// seekOnlyContainer recognizes "SEEK" and describes one stream, but its
// demuxer needs random access.
type seekOnlyContainer struct{}

func (seekOnlyContainer) Name() string         { return "seek-only-fake" }
func (seekOnlyContainer) Extensions() []string { return nil }

func (seekOnlyContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [4]byte
	n, _ := r.ReadAt(head[:], 0)
	return n == 4 && string(head[:]) == "SEEK", nil
}

func (seekOnlyContainer) NewDemuxer(_ context.Context, in media.Input, _ media.DemuxOptions) (media.Demuxer, error) {
	if !in.RandomAccess() {
		return nil, media.ErrSeekRequired
	}
	return seekOnlyDemuxer{}, nil
}

type seekOnlyDemuxer struct{}

func (seekOnlyDemuxer) Streams() []media.Stream           { return []media.Stream{rdStream("")} }
func (seekOnlyDemuxer) ReadPacket() (media.Packet, error) { return media.Packet{}, io.EOF }
func (seekOnlyDemuxer) Close() error                      { return nil }

func TestProbeDescribesForwardOnlyInput(t *testing.T) {
	ctx := context.Background()
	content := []byte("SEEK and some more bytes")
	info, err := media.Probe(ctx, struct{ io.Reader }{bytes.NewReader(content)})
	if err != nil || info.Container != "seek-only-fake" || len(info.Streams) != 1 || info.Streams[0].Format.RateHz != 1000 {
		t.Fatalf("forward-only Probe = %+v, %v", info, err)
	}
	// Decoding still needs random access.
	_, err = media.NewReader[int16](ctx, struct{ io.Reader }{bytes.NewReader(content)})
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("forward-only NewReader = %v", err)
	}
	if _, err := media.NewReader[int16](ctx, bytes.NewReader(content)); err != nil {
		t.Fatalf("random access NewReader: %v", err)
	}
}

func TestReaderStopsAfterCancelWithBufferedFrames(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r, err := media.NewReader[int16](ctx, bytes.NewReader(basic(32, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	one := audio.Buffer[int16]{make([]int16, 1)}
	if n, err := r.ReadFrames(one); n != 1 || err != nil {
		t.Fatalf("first read = %d, %v", n, err)
	}
	// The rest of the packet is decoded already, and still not delivered.
	cancel()
	if n, err := r.ReadFrames(one); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel = %d, %v", n, err)
	}
	if _, err := r.NextBlock(); !errors.Is(err, context.Canceled) {
		t.Fatalf("NextBlock after cancel = %v", err)
	}
}

func TestSeekPastTheEnd(t *testing.T) {
	// A known length refuses a target beyond it, at the end it is allowed.
	known := mustReader[int16](t, basic(32, func(s *rdScenario) { s.seek = true }))
	seeker := known.(audio.FrameSeeker)
	if err := seeker.SeekFrame(33); err == nil {
		t.Fatal("seek beyond a known length succeeded")
	}
	if err := seeker.SeekFrame(32); err != nil {
		t.Fatalf("seek to the end: %v", err)
	}
	if _, err := known.NextBlock(); err != io.EOF {
		t.Fatalf("read at the end: %v", err)
	}

	// An unknown length lands at the end, and the next read reports it.
	unknown := mustReader[int16](t, basic(32, func(s *rdScenario) {
		s.seek = true
		s.streams[0].Frames = media.NoTime
	}))
	if _, ok := unknown.(audio.FrameCounter); ok {
		if _, known := unknown.(audio.FrameCounter).FrameCount(); known {
			t.Fatal("the length is known")
		}
	}
	if err := unknown.(audio.FrameSeeker).SeekFrame(1000); err != nil {
		t.Fatalf("seek beyond an unknown length: %v", err)
	}
	if n, err := unknown.ReadFrames(audio.Buffer[int16]{make([]int16, 4)}); n != 0 || err != io.EOF {
		t.Fatalf("read after the seek = %d, %v", n, err)
	}

	// A rendered module has a known length too.
	module := mustReader[int16](t, []byte("RDMD\x00"))
	if err := module.(audio.FrameSeeker).SeekFrame(rdModuleFrames + 1); err == nil {
		t.Fatal("module seek beyond its length succeeded")
	}
	if err := module.(audio.FrameSeeker).SeekFrame(rdModuleFrames); err != nil {
		t.Fatalf("module seek to its end: %v", err)
	}
}
