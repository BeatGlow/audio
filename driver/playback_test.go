package driver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

var (
	s16 = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	f32 = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
)

// recorder is the sink side of a fake stream.
type recorder[T audio.Sample] struct {
	format  audio.Format
	samples []T
}

func (r *recorder[T]) PCMFormat() audio.Format { return r.format }

func (r *recorder[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	r.samples = append(r.samples, src[0]...)
	return src.Frames(), nil
}

type fakeStream struct {
	format    audio.Format
	sink      any
	positions bool
	drains    int
	closed    bool

	pauses, resumes, drops int
	onDrop                 func()
	frames                 int64 // Reported by Position.
	buffer, period         int   // Reported by BufferFrames.
	delay                  time.Duration
}

func (s *fakeStream) PCMFormat() audio.Format   { return s.format }
func (s *fakeStream) PreferredBlockFrames() int { return 4 }
func (s *fakeStream) BufferFrames() (int, int)  { return s.buffer, s.period }
func (s *fakeStream) Sink() any                 { return s.sink }
func (s *fakeStream) NamesChannels() bool       { return s.positions }
func (s *fakeStream) Drain() error              { s.drains++; return nil }
func (s *fakeStream) Close() error              { s.closed = true; return nil }
func (s *fakeStream) Pause() error              { s.pauses++; return nil }
func (s *fakeStream) Resume() error             { s.resumes++; return nil }

func (s *fakeStream) Drop() error {
	s.drops++
	if s.onDrop != nil {
		s.onDrop()
	}
	return nil
}

func (s *fakeStream) Position() (int64, time.Duration, error) { return s.frames, s.delay, nil }

// fakeBackend opens streams that follow its knobs.
type fakeBackend struct {
	device    audio.Layout
	positions bool                    // Reported by every stream.
	refuse    func(audio.Format) bool // Open fails for these requests.
	rate      int                     // Replaces the requested rate when set.
	reorder   bool                    // Reverses the opened layout.
	opens     []audio.Format          // Every open request.
	exclusive bool                    // Open fails while a stream is open.
	timings   []playbackOptions       // The timing of every open request.
	streams   []*fakeStream
}

func (b *fakeBackend) layout() audio.Layout { return b.device }

func (b *fakeBackend) open(_ context.Context, format audio.Format, timing playbackOptions) (stream, error) {
	b.opens = append(b.opens, format.Clone())
	b.timings = append(b.timings, timing)
	if b.exclusive && slices.ContainsFunc(b.streams, func(s *fakeStream) bool { return !s.closed }) {
		return nil, errors.New("fake: device or resource busy")
	}
	if b.refuse != nil && b.refuse(format) {
		return nil, errors.New("fake: refused")
	}
	got := format.Clone()
	if b.rate != 0 {
		got.RateHz = b.rate
	}
	if b.reorder {
		slices.Reverse(got.Layout)
	}
	s := &fakeStream{format: got, positions: b.positions}
	// Size as a device does, at the rate it opened.
	s.period = int(int64(got.RateHz) * int64(timing.period) / int64(time.Second))
	s.buffer = int(int64(got.RateHz) * int64(timing.buffer) / int64(time.Second))
	switch got.Encoding {
	case s16:
		s.sink = &recorder[int16]{format: got}
	case f32:
		s.sink = &recorder[float32]{format: got}
	default:
		return nil, errors.New("fake: unsupported encoding")
	}
	b.streams = append(b.streams, s)
	return s, nil
}

func (b *fakeBackend) last() *fakeStream { return b.streams[len(b.streams)-1] }

func newFake(t *testing.T, device audio.Layout, mixing Mixing) (*fakeBackend, *playback) {
	t.Helper()
	b := &fakeBackend{device: device, positions: true}
	p := newPlayback(t.Context(), b)
	if err := p.SetMixing(mixing); err != nil {
		t.Fatal(err)
	}
	return b, p
}

func rawSource[T audio.Sample](t *testing.T, format audio.Format) audio.Source[T] {
	t.Helper()
	source, err := audio.NewRawSource[T](bytes.NewReader(nil), format, binary.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func format51(enc audio.Encoding) audio.Format {
	return audio.Format{RateHz: 48000, Layout: audio.Surround51Layout, Encoding: enc}
}

func stereo(rate int, enc audio.Encoding) audio.Format {
	return audio.Format{RateHz: rate, Layout: audio.StereoLayout, Encoding: enc}
}

func TestOpenPlayback_RejectsNilContext(t *testing.T) {
	var ctx context.Context
	if p, err := OpenPlayback(ctx, ""); p != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("got %v, %v", p, err)
	}
}

func TestSetMixing_RejectsUnknownStrategy(t *testing.T) {
	_, p := newFake(t, audio.StereoLayout, MixAuto)
	for _, m := range []Mixing{-1, 3, 99} {
		if err := p.SetMixing(m); err == nil {
			t.Errorf("SetMixing(%d) succeeded", m)
		}
	}
	if err := p.SetMixing(MixBackend); err != nil {
		t.Fatal(err)
	}
}

func TestPCMFormat_IsZeroUntilConfigured(t *testing.T) {
	_, p := newFake(t, audio.StereoLayout, MixAuto)
	if got := p.PCMFormat(); got.RateHz != 0 || got.Layout != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestConnect_ReturnsIdenticalSourceWhenBackendAcceptsEverything(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	source := rawSource[float32](t, format51(f32))
	got, sink, err := Connect[float32](p, source)
	if err != nil {
		t.Fatal(err)
	}
	if got != source {
		t.Fatal("Connect converted a source the device accepted")
	}
	if len(b.opens) != 1 || !b.opens[0].Equal(format51(f32)) {
		t.Fatalf("opens %+v", b.opens)
	}
	if want := format51(f32); !sink.PCMFormat().Equal(want) {
		t.Fatalf("sink format %+v, want %+v", sink.PCMFormat(), want)
	}
	if _, ok := sink.(audio.BlockSizeHint); !ok {
		t.Fatal("sink lacks BlockSizeHint")
	}
}

func TestMixAuto_FallsBackToStereoWhenBackendCannotPlaySurround(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeBackend)
	}{
		{"backend reports no positions", func(b *fakeBackend) { b.positions = false }},
		{"backend refuses the open", func(b *fakeBackend) { b.refuse = func(f audio.Format) bool { return len(f.Layout) > 2 } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := newFake(t, audio.StereoLayout, MixAuto)
			tc.setup(b)
			got, sink, err := Connect[float32](p, rawSource[float32](t, format51(f32)))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(sink.PCMFormat().Layout, audio.StereoLayout) || !slices.Equal(got.PCMFormat().Layout, audio.StereoLayout) {
				t.Fatalf("source %+v, sink %+v", got.PCMFormat(), sink.PCMFormat())
			}
			if !slices.Equal(p.PCMFormat().Layout, audio.StereoLayout) {
				t.Fatalf("playback format %+v", p.PCMFormat())
			}
			for _, s := range b.streams[:len(b.streams)-1] {
				if !s.closed {
					t.Fatal("a refused stream stayed open")
				}
			}
		})
	}
}

func TestMixAuto_TriesDeviceLayoutBeforeStereo(t *testing.T) {
	b, p := newFake(t, audio.Surround51Layout, MixAuto)
	b.refuse = func(f audio.Format) bool { return slices.Equal(f.Layout, audio.Surround71Layout) }
	if _, _, err := Connect[float32](p, rawSource[float32](t, audio.Format{RateHz: 48000, Layout: audio.Surround71Layout, Encoding: f32})); err != nil {
		t.Fatal(err)
	}
	if len(b.opens) != 2 || !slices.Equal(b.opens[1].Layout, audio.Surround51Layout) {
		t.Fatalf("opens %+v", b.opens)
	}
}

func TestMixAudio_AlwaysOpensDeviceLayout(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAudio)
	_, sink, err := Connect[float32](p, rawSource[float32](t, format51(f32)))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.opens) != 1 || !slices.Equal(b.opens[0].Layout, audio.StereoLayout) {
		t.Fatalf("opens %+v", b.opens)
	}
	if !slices.Equal(sink.PCMFormat().Layout, audio.StereoLayout) {
		t.Fatalf("sink %+v", sink.PCMFormat())
	}
}

func TestMixBackend_FailsWithErrFormatWhenBackendRefusesSourceLayout(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixBackend)
	b.refuse = func(f audio.Format) bool { return len(f.Layout) > 2 }
	_, _, err := Connect[float32](p, rawSource[float32](t, format51(f32)))
	if !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("err %v, want ErrFormat", err)
	}
	// F32 first, then the integer encodings a hw: device may have.
	if len(b.opens) != 4 || b.opens[0].Encoding != f32 {
		t.Fatalf("opens %+v", b.opens)
	}
	for _, o := range b.opens {
		if !slices.Equal(o.Layout, format51(f32).Layout) {
			t.Fatalf("MixBackend opened another layout: %+v", b.opens)
		}
	}
	if p.PCMFormat().RateHz != 0 {
		t.Fatal("failed Configure fixed a format")
	}
}

// TestPlaybackTiming passes the requested times to the backend, which sizes
// them at the rate it opened, and reports what it opened.
func TestPlaybackTiming(t *testing.T) {
	b := &fakeBackend{device: audio.StereoLayout, positions: true, rate: 192000}
	openBackend = func(context.Context, string) (backend, error) { return b, nil }
	t.Cleanup(func() { openBackend = platformBackend })
	pb, err := OpenPlayback(t.Context(), "", WithBufferTime(100*time.Millisecond), WithPeriodTime(10*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if buffer, period := pb.BufferFrames(); buffer != 0 || period != 0 {
		t.Fatalf("before Configure: %d, %d", buffer, period)
	}
	got, err := pb.Configure(stereo(44100, f32))
	if err != nil {
		t.Fatal(err)
	}
	want := playbackOptions{period: 10 * time.Millisecond, buffer: 100 * time.Millisecond}
	if len(b.timings) != 1 || b.timings[0] != want {
		t.Fatalf("timings %+v, want %+v", b.timings, want)
	}
	buffer, period := pb.BufferFrames()
	if got.RateHz != 192000 || buffer != 19200 || period != 1920 {
		t.Fatalf("rate %d, buffer %d, period %d; want 192000, 19200, 1920", got.RateHz, buffer, period)
	}
	if _, err := OpenPlayback(t.Context(), "", WithBufferTime(-1)); err == nil {
		t.Error("a negative buffer time opened")
	}
}

// TestConfigure_ReopensExclusiveDevice changes the format on a device that
// allows one open at a time, as an ALSA hw: PCM or a plug over one does.
func TestConfigure_ReopensExclusiveDevice(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	b.exclusive = true
	if _, err := p.Configure(stereo(44100, f32)); err != nil {
		t.Fatal(err)
	}
	gen := p.gen
	p.written, p.drained = true, true // Played a track and drained it.

	got, err := p.Configure(stereo(48000, f32))
	if err != nil {
		t.Fatalf("format change on an exclusive device: %v", err)
	}
	if got.RateHz != 48000 || len(b.streams) != 2 || !b.streams[0].closed || b.streams[1].closed {
		t.Fatalf("got %+v, streams %d, first closed %v", got, len(b.streams), b.streams[0].closed)
	}
	if p.gen <= gen || p.written || p.drained {
		t.Fatalf("gen %d (was %d), written %v, drained %v", p.gen, gen, p.written, p.drained)
	}

	// A format the device refuses leaves the Playback unconfigured.
	gen = p.gen
	b.refuse = func(f audio.Format) bool { return f.RateHz == 96000 }
	if _, err := p.Configure(stereo(96000, f32)); err == nil {
		t.Fatal("Configure succeeded on a refused format")
	}
	if !b.streams[1].closed || p.stream != nil || !p.PCMFormat().Equal(audio.Format{}) || p.gen <= gen {
		t.Fatalf("after a failed reopen: stream %v, format %+v, gen %d", p.stream, p.PCMFormat(), p.gen)
	}
	if frames, _, err := p.Position(); frames != 0 || err != nil {
		t.Errorf("Position after a failed reopen = %d, %v; want zero as before Configure", frames, err)
	}
	// The next track still configures.
	if got, err := p.Configure(stereo(48000, f32)); err != nil || got.RateHz != 48000 {
		t.Fatalf("Configure after a failed reopen: %+v, %v", got, err)
	}
	if p.gen <= gen {
		t.Fatalf("gen %d did not advance", p.gen)
	}
}

// TestConfigure_FallsBackToAnIntegerEncoding plays float32 on a device that
// opens only S16, as a hw: ALSA PCM may.
func TestConfigure_FallsBackToAnIntegerEncoding(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	s16 := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	b.refuse = func(f audio.Format) bool { return f.Encoding != s16 }
	src := rawSource[float32](t, audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: f32})
	_, sink, err := Connect[float32](p, src)
	if err != nil {
		t.Fatal(err)
	}
	if got := sink.PCMFormat().Encoding; got != f32 {
		t.Fatalf("sink encoding %+v, want the source's", got)
	}
	if got := p.PCMFormat().Encoding; got != s16 {
		t.Fatalf("device encoding %+v, want S16", got)
	}
	// The first pass tries F32 in every layout, the second the integers.
	want := []audio.Format{
		{RateHz: 48000, Layout: audio.StereoLayout, Encoding: f32},
		{RateHz: 48000, Layout: audio.MonoLayout, Encoding: f32},
		{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 32}},
		{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}},
		{RateHz: 48000, Layout: audio.StereoLayout, Encoding: s16},
	}
	if !slices.EqualFunc(b.opens, want, func(a, b audio.Format) bool { return a.Equal(b) }) {
		t.Fatalf("opens %+v, want %+v", b.opens, want)
	}
}

func TestMixBackend_AcceptsOpenedLayoutEvenWithoutPositions(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixBackend)
	b.positions = false
	if _, _, err := Connect[float32](p, rawSource[float32](t, format51(f32))); err != nil {
		t.Fatalf("MixBackend takes what the backend opens: %v", err)
	}
}

func TestConnect_ResamplesWhenBackendChangesRate(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	b.rate = 44100
	source := rawSource[float32](t, stereo(48000, f32))
	got, sink, err := Connect[float32](p, source)
	if err != nil {
		t.Fatal(err)
	}
	if got == source || got.PCMFormat().RateHz != 44100 || sink.PCMFormat().RateHz != 44100 {
		t.Fatalf("source %+v, sink %+v", got.PCMFormat(), sink.PCMFormat())
	}
	if !got.PCMFormat().Equal(sink.PCMFormat()) {
		t.Fatal("source and sink formats differ")
	}
}

func TestConnect_FollowsLayoutOrderTheBackendOpened(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	b.reorder = true
	got, sink, err := Connect[float32](p, rawSource[float32](t, stereo(48000, f32)))
	if err != nil {
		t.Fatal(err)
	}
	want := audio.Layout{audio.FrontRight, audio.FrontLeft}
	if !slices.Equal(sink.PCMFormat().Layout, want) || !slices.Equal(got.PCMFormat().Layout, want) {
		t.Fatalf("source %+v, sink %+v", got.PCMFormat(), sink.PCMFormat())
	}
	if len(b.opens) != 1 {
		t.Fatalf("opens %+v", b.opens)
	}
}

func TestSink_WritesSamplesUnchangedWhenBackendHasTheEncoding(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	_, sink, err := Connect[int16](p, rawSource[int16](t, stereo(48000, s16)))
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[int16]{{1, 2}, {3, 4}}
	if n, err := sink.WriteFrames(block); err != nil || n != 2 {
		t.Fatalf("wrote %d, %v", n, err)
	}
	if got := b.last().sink.(*recorder[int16]).samples; !slices.Equal(got, []int16{1, 2}) {
		t.Fatalf("samples %v", got)
	}
}

func TestSink_ConvertsSamplesWhenBackendLacksTheEncoding(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	b.refuse = func(f audio.Format) bool { return f.Encoding == s16 }
	_, sink, err := Connect[int16](p, rawSource[int16](t, stereo(48000, s16)))
	if err != nil {
		t.Fatal(err)
	}
	if got := sink.PCMFormat().Encoding; got != s16 {
		t.Fatalf("sink encoding %+v", got)
	}
	if n, err := sink.WriteFrames(audio.Buffer[int16]{{16384, -16384}, {0, 0}}); err != nil || n != 2 {
		t.Fatalf("wrote %d, %v", n, err)
	}
	if got := b.last().sink.(*recorder[float32]).samples; !slices.Equal(got, []float32{0.5, -0.5}) {
		t.Fatalf("samples %v", got)
	}
}

func TestConnect_OpensUnsignedSourcesAsFloat32(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	u8 := audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}
	if _, _, err := Connect[uint8](p, rawSource[uint8](t, stereo(48000, u8))); err != nil {
		t.Fatal(err)
	}
	if len(b.opens) != 1 || b.opens[0].Encoding != f32 {
		t.Fatalf("opens %+v", b.opens)
	}
}

func TestPlaybackSource_FailsBeforeConfigure(t *testing.T) {
	_, p := newFake(t, audio.StereoLayout, MixAuto)
	if _, err := PlaybackSource[float32](p, rawSource[float32](t, stereo(48000, f32))); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("PlaybackSource err %v, want ErrFormat", err)
	}
}

func TestConnectAndPlaybackSource_RejectNilArguments(t *testing.T) {
	_, p := newFake(t, audio.StereoLayout, MixAuto)
	source := rawSource[float32](t, stereo(48000, f32))
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"Connect nil source", func() error { _, _, err := Connect[float32](p, nil); return err }},
		{"Connect nil playback", func() error { _, _, err := Connect[float32](nil, source); return err }},
		{"PlaybackSource nil source", func() error { _, err := PlaybackSource[float32](p, nil); return err }},
		{"PlaybackSource nil playback", func() error { _, err := PlaybackSource[float32](nil, source); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("err %v, want ErrFormat", err)
			}
		})
	}
}

func TestConfigure_ChangesFormatOnlyBeforeWritesOrAfterDrain(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	first := stereo(48000, f32)
	_, sink, err := Connect[float32](p, rawSource[float32](t, first))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Configure(first); err != nil || len(b.opens) != 1 {
		t.Fatalf("equal Configure: %v, opens %d", err, len(b.opens))
	}
	second := stereo(44100, f32)
	// Before any write the format may change.
	if _, err := p.Configure(second); err != nil || len(b.opens) != 2 || !b.streams[0].closed {
		t.Fatalf("Configure before write: %v, opens %d", err, len(b.opens))
	}
	if _, err := sink.WriteFrames(audio.Buffer[float32]{{0}, {0}}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("stale sink err %v, want ErrFormat", err)
	}
	_, sink, err = Connect[float32](p, rawSource[float32](t, second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sink.WriteFrames(audio.Buffer[float32]{{0}, {0}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Configure(first); err == nil {
		t.Fatal("Configure changed the format after a write")
	}
	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}
	if got, err := p.Configure(first); err != nil || got.RateHz != 48000 || len(b.opens) != 3 {
		t.Fatalf("Configure after Drain: %+v, %v, opens %d", got, err, len(b.opens))
	}
}

func TestClose_ReleasesStreamAndRefusesFurtherConfigure(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	if _, _, err := Connect[float32](p, rawSource[float32](t, stereo(48000, f32))); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil || !b.last().closed {
		t.Fatalf("Close: %v, closed %v", err, b.last().closed)
	}
	if _, err := p.Configure(stereo(48000, f32)); err == nil {
		t.Fatal("Configure after Close succeeded")
	}
}
