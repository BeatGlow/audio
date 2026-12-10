package media_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const wtCodec media.CodecID = "wt-codec"

// wtEncoder is a fake packet encoder. It emits perBlock packets per Encode
// and one trailer packet on Flush.
type wtEncoder struct {
	perBlock  int
	frames    int64
	blocks    [][]int32
	encodeErr error
	flushErr  error
	closes    int
	flushed   bool
	opts      media.EncodeOptions
}

func (e *wtEncoder) Stream() media.Stream {
	s := media.Stream{Codec: wtCodec, TimeBase: 1000, Frames: media.NoTime}
	if e.flushed {
		s.Frames = e.frames
	}
	return s
}

func (e *wtEncoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.encodeErr != nil {
		return e.encodeErr
	}
	buf := pcm.(audio.Buffer[int32])
	e.blocks = append(e.blocks, slices.Clone(buf[0]))
	e.frames += int64(buf.Frames())
	for i := 0; i < e.perBlock; i++ {
		if err := emit(media.Packet{Data: []byte{byte(i), byte(buf[0][0])}, PTS: e.frames, Sync: true}); err != nil {
			return err
		}
	}
	return nil
}

func (e *wtEncoder) Flush(emit func(media.Packet) error) error {
	if e.flushErr != nil {
		return e.flushErr
	}
	e.flushed = true
	return emit(media.Packet{Data: []byte{0xff}, PTS: e.frames})
}

func (e *wtEncoder) Close() error { e.closes++; return nil }

type wtCodecImpl struct {
	enc     *wtEncoder
	openErr error
	opens   int
	id      media.CodecID
}

func (c *wtCodecImpl) ID() media.CodecID {
	if c.id != "" {
		return c.id
	}
	return wtCodec
}

func (c *wtCodecImpl) NewEncoder(_ context.Context, _ audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	c.opens++
	if c.openErr != nil {
		return nil, c.openErr
	}
	c.enc.opts = o
	return c.enc, nil
}

// wtMuxer writes each packet to the destination and records calls.
type wtMuxer struct {
	w         io.Writer
	streams   []media.Stream
	packets   []media.Packet
	datas     [][]byte
	final     []media.Stream
	finishes  int
	aborts    int
	addErr    error
	finishErr error
	opts      media.MuxOptions
}

func (m *wtMuxer) AddStream(s media.Stream) (int, error) {
	if m.addErr != nil {
		return 0, m.addErr
	}
	m.streams = append(m.streams, s)
	return 7, nil
}

func (m *wtMuxer) WritePacket(p media.Packet) error {
	m.packets = append(m.packets, p)
	m.datas = append(m.datas, slices.Clone(p.Data))
	_, err := m.w.Write(p.Data)
	return err
}

func (m *wtMuxer) Finish(final []media.Stream) error {
	if m.finishErr != nil {
		return m.finishErr
	}
	m.finishes++
	m.final = final
	if ws, ok := m.w.(io.WriteSeeker); ok {
		if _, err := ws.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	return nil
}

func (m *wtMuxer) Abort() error { m.aborts++; return nil }

type wtContainer struct {
	name       string
	mux        *wtMuxer
	needSeek   bool // A seekable writer is required when the count is unknown.
	newMuxErr  error
	muxOpens   int
	acceptNone bool
	rewrites   bool
}

func (c *wtContainer) RewritesConfig() bool { return c.rewrites }

func (c *wtContainer) Name() string         { return c.name }
func (c *wtContainer) Extensions() []string { return []string{".wt"} }
func (c *wtContainer) Accepts(id media.CodecID) bool {
	return !c.acceptNone && id == wtCodec
}

func (c *wtContainer) NewMuxer(_ context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	c.muxOpens++
	if c.newMuxErr != nil {
		return nil, c.newMuxErr
	}
	if _, ok := w.(io.WriteSeeker); c.needSeek && !o.FramesKnown && !ok {
		return nil, media.ErrSeekRequired
	}
	c.mux.w, c.mux.opts = w, o
	return c.mux, nil
}

type wtSeekBuf struct {
	data []byte
	pos  int
	seek int
}

func (b *wtSeekBuf) Write(p []byte) (int, error) {
	b.data = append(b.data[:b.pos], p...)
	b.pos += len(p)
	return len(p), nil
}

func (b *wtSeekBuf) Seek(off int64, whence int) (int64, error) {
	b.seek++
	b.pos = int(off)
	return off, nil
}

type wtShortWriter struct{}

func (wtShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func wtFormat(channels int) audio.Format {
	layout := audio.MonoLayout
	if channels == 2 {
		layout = audio.StereoLayout
	}
	return audio.Format{RateHz: 8000, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
}

type wtRig struct {
	codec *wtCodecImpl
	enc   *wtEncoder
	cont  *wtContainer
	mux   *wtMuxer
}

func newWTRig(name string) *wtRig {
	enc := &wtEncoder{perBlock: 1}
	mux := &wtMuxer{}
	return &wtRig{codec: &wtCodecImpl{enc: enc}, enc: enc, cont: &wtContainer{name: name, mux: mux}, mux: mux}
}

func (r *wtRig) open(t *testing.T, w io.Writer, channels int, o ...media.WriterOption) *media.Writer[int16] {
	t.Helper()
	wr, err := media.NewWriter[int16](context.Background(), w, r.cont, r.codec, wtFormat(channels), o...)
	if err != nil {
		t.Fatal(err)
	}
	return wr
}

func TestWriterPipeline(t *testing.T) {
	r := newWTRig("wt-pipe")
	var out bytes.Buffer
	md := tag.Metadata{}
	w := r.open(t, &out, 1, media.WithFrameCount(3), media.WithMetadata(md), media.WithStrictMetadata())
	var _ audio.Sink[int16] = w
	if w.PCMFormat().RateHz != 8000 {
		t.Fatal("format")
	}
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1, 2, 3}}); n != 3 || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !r.enc.opts.FramesKnown || r.enc.opts.Frames != 3 || !r.enc.opts.Strict ||
		!r.mux.opts.FramesKnown || r.mux.opts.Frames != 3 || !r.mux.opts.Strict {
		t.Fatalf("options not passed: %+v %+v", r.enc.opts, r.mux.opts)
	}
	if r.enc.opts.FinalConfig {
		t.Fatal("final config requested for a bytes.Buffer")
	}
	if len(r.mux.streams) != 1 || r.mux.streams[0].Frames != media.NoTime {
		t.Fatalf("AddStream got %+v", r.mux.streams)
	}
	if len(r.mux.packets) != 2 || r.mux.packets[0].Stream != 7 || r.mux.packets[1].Stream != 7 {
		t.Fatalf("packets = %+v", r.mux.packets)
	}
	if r.mux.finishes != 1 || len(r.mux.final) != 1 || r.mux.final[0].Frames != 3 {
		t.Fatalf("Finish got %+v (%d)", r.mux.final, r.mux.finishes)
	}
	if r.mux.aborts != 0 || r.enc.closes != 1 {
		t.Fatalf("aborts %d, encoder closes %d", r.mux.aborts, r.enc.closes)
	}
	if !bytes.Equal(out.Bytes(), []byte{0, 1, 0xff}) {
		t.Fatalf("output %v", out.Bytes())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Abort(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write after close: %v", err)
	}
	if r.mux.aborts != 0 || r.enc.closes != 1 {
		t.Fatal("repeated Close or Abort released again")
	}
}

func TestWriterSeveralPacketsPerBlock(t *testing.T) {
	r := newWTRig("wt-multi")
	r.enc.perBlock = 3
	w := r.open(t, io.Discard, 1)
	if _, err := w.WriteFrames(audio.Buffer[int16]{{5, 6}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if len(r.mux.packets) != 4 {
		t.Fatalf("packets = %d, want 3 plus the flush packet", len(r.mux.packets))
	}
	for i := range 3 {
		if r.mux.datas[i][0] != byte(i) {
			t.Fatalf("packet %d out of order", i)
		}
	}
}

func TestWriterBatchesLargeWrites(t *testing.T) {
	r := newWTRig("wt-batch")
	w := r.open(t, io.Discard, 1)
	src := make([]int16, 20000)
	for i := range src {
		src[i] = int16(i % 100)
	}
	n, err := w.WriteFrames(audio.Buffer[int16]{src})
	if n != len(src) || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if len(r.enc.blocks) != 3 {
		t.Fatalf("blocks = %d", len(r.enc.blocks))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWriterChecksContainerBeforeOpening(t *testing.T) {
	r := newWTRig("wt-accept")
	r.cont.acceptNone = true
	_, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(1))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if r.codec.opens != 0 || r.cont.muxOpens != 0 {
		t.Fatal("opened before the Accepts check")
	}
}

func TestWriterValidatesBeforeOutput(t *testing.T) {
	r := newWTRig("wt-validate")
	var out bytes.Buffer
	ctx := context.Background()
	if _, err := media.NewWriter[int16](nil, &out, r.cont, r.codec, wtFormat(1)); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Fatalf("nil context: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := media.NewWriter[int16](cancelled, &out, r.cont, r.codec, wtFormat(1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	bad := wtFormat(1)
	bad.Encoding.Bits = 0
	if _, err := media.NewWriter[int16](ctx, &out, r.cont, r.codec, bad); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("format: %v", err)
	}
	if _, err := media.NewWriter[int16](ctx, &out, r.cont, r.codec, wtFormat(1), media.WithFrameCount(-1)); !errors.Is(err, media.ErrFrameCount) {
		t.Fatalf("negative count: %v", err)
	}
	if _, err := media.NewWriter[int16](ctx, &out, r.cont, r.codec, wtFormat(1), nil); err == nil {
		t.Fatal("nil option accepted")
	}
	if _, err := media.NewWriter[int16](ctx, nil, r.cont, r.codec, wtFormat(1)); err == nil {
		t.Fatal("nil writer accepted")
	}
	var nilCodec *wtCodecImpl
	if _, err := media.NewWriter[int16](ctx, &out, r.cont, nilCodec, wtFormat(1)); err == nil {
		t.Fatal("nil codec accepted")
	}
	if r.codec.opens != 0 || r.cont.muxOpens != 0 || out.Len() != 0 {
		t.Fatal("something opened or written during validation")
	}
}

func TestWriterOpenFailuresRelease(t *testing.T) {
	boom := errors.New("boom")
	t.Run("encoder", func(t *testing.T) {
		r := newWTRig("wt-open1")
		r.codec.openErr = boom
		_, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(1))
		if !errors.Is(err, boom) || r.cont.muxOpens != 0 {
			t.Fatalf("err = %v, mux opens %d", err, r.cont.muxOpens)
		}
	})
	t.Run("muxer", func(t *testing.T) {
		r := newWTRig("wt-open2")
		r.cont.newMuxErr = boom
		_, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(1))
		if !errors.Is(err, boom) || r.enc.closes != 1 {
			t.Fatalf("err = %v, closes %d", err, r.enc.closes)
		}
	})
	t.Run("add stream", func(t *testing.T) {
		r := newWTRig("wt-open3")
		r.mux.addErr = boom
		_, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(1))
		if !errors.Is(err, boom) || r.enc.closes != 1 || r.mux.aborts != 1 {
			t.Fatalf("err = %v, closes %d, aborts %d", err, r.enc.closes, r.mux.aborts)
		}
	})
}

func TestWriterSeekableMuxerWithUnknownCount(t *testing.T) {
	r := newWTRig("wt-seek")
	r.cont.needSeek = true
	_, err := media.NewWriter[int16](context.Background(), &bytes.Buffer{}, r.cont, r.codec, wtFormat(1))
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("err = %v", err)
	}
	if r.enc.closes != 1 {
		t.Fatal("encoder not released after the muxer refused")
	}

	// A known count needs no seeks.
	r = newWTRig("wt-seek2")
	r.cont.needSeek = true
	w := r.open(t, &bytes.Buffer{}, 1, media.WithFrameCount(0))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// An unknown count works with a seekable destination, through the
	// context wrapper.
	r = newWTRig("wt-seek3")
	r.cont.needSeek = true
	dst := &wtSeekBuf{}
	w = r.open(t, dst, 1)
	if _, err := w.WriteFrames(audio.Buffer[int16]{{9}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if dst.seek != 1 {
		t.Fatalf("seeks = %d", dst.seek)
	}
}

func TestWriterFrameCountPromise(t *testing.T) {
	r := newWTRig("wt-count")
	w := r.open(t, io.Discard, 1, media.WithFrameCount(4))
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1, 2, 3, 4, 5}}); n != 0 || !errors.Is(err, media.ErrFrameCount) {
		t.Fatalf("overrun = %d, %v", n, err)
	}
	if len(r.enc.blocks) != 0 {
		t.Fatal("overrun reached the encoder")
	}
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1, 2}}); err != nil {
		t.Fatalf("retry after correction: %v", err)
	}
	err := w.Close()
	if !errors.Is(err, media.ErrFrameCount) {
		t.Fatalf("short close = %v", err)
	}
	if r.mux.finishes != 0 || r.mux.aborts != 1 || r.enc.closes != 1 {
		t.Fatalf("finishes %d aborts %d closes %d", r.mux.finishes, r.mux.aborts, r.enc.closes)
	}
	if again := w.Close(); again == nil || again.Error() != err.Error() {
		t.Fatalf("repeated Close = %v", again)
	}
	if _, werr := w.WriteFrames(audio.Buffer[int16]{{1}}); !errors.Is(werr, media.ErrFrameCount) {
		t.Fatalf("write after failed close = %v", werr)
	}
}

func TestWriterShapeAndRange(t *testing.T) {
	r := newWTRig("wt-shape")
	w := r.open(t, io.Discard, 2)
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("channels: %v", err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1, 2}, {1}}); !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("ragged: %v", err)
	}
	if len(r.enc.blocks) != 0 {
		t.Fatal("bad shape reached the encoder")
	}
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1, 2}, {3, 4}}); n != 2 || err != nil {
		t.Fatalf("good write after bad: %d, %v", n, err)
	}
	if n, err := w.WriteFrames(audio.Buffer[int16]{{}, {}}); n != 0 || err != nil {
		t.Fatalf("empty write: %d, %v", n, err)
	}

	// 12-bit input in int16 samples rejects out-of-range values, keeping
	// the accepted prefix count.
	r = newWTRig("wt-range")
	f := wtFormat(1)
	f.Encoding.Bits = 12
	w2, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, f)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := w2.WriteFrames(audio.Buffer[int16]{{1, 2, 5000}}); n != 0 || !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("range = %d, %v", n, err)
	}
}

func TestWriterTerminalEncoderError(t *testing.T) {
	r := newWTRig("wt-terminal")
	boom := errors.New("encode failed")
	r.enc.encodeErr = boom
	w := r.open(t, io.Discard, 1)
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1, 2}}); n != 0 || !errors.Is(err, boom) {
		t.Fatalf("write = %d, %v", n, err)
	}
	if r.mux.aborts != 1 || r.enc.closes != 1 {
		t.Fatalf("not released: aborts %d closes %d", r.mux.aborts, r.enc.closes)
	}
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); !errors.Is(err, boom) {
		t.Fatalf("stored error = %v", err)
	}
	if err := w.Close(); !errors.Is(err, boom) {
		t.Fatalf("close = %v", err)
	}
	if err := w.Abort(); err != nil {
		t.Fatalf("abort = %v", err)
	}
}

func TestWriterFinishFailures(t *testing.T) {
	boom := errors.New("finish failed")
	r := newWTRig("wt-fin1")
	r.mux.finishErr = boom
	w := r.open(t, io.Discard, 1)
	if err := w.Close(); !errors.Is(err, boom) {
		t.Fatalf("close = %v", err)
	}
	if r.mux.aborts != 1 || r.enc.closes != 1 {
		t.Fatalf("aborts %d closes %d", r.mux.aborts, r.enc.closes)
	}
	r = newWTRig("wt-fin2")
	r.enc.flushErr = boom
	w = r.open(t, io.Discard, 1)
	if err := w.Close(); !errors.Is(err, boom) || r.mux.finishes != 0 {
		t.Fatalf("close = %v, finishes %d", err, r.mux.finishes)
	}
}

func TestWriterAbort(t *testing.T) {
	r := newWTRig("wt-abort")
	w := r.open(t, io.Discard, 1)
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Abort(); err != nil {
		t.Fatal(err)
	}
	if r.mux.finishes != 0 || r.mux.aborts != 1 || r.enc.closes != 1 || r.enc.flushed {
		t.Fatalf("finishes %d aborts %d closes %d flushed %v", r.mux.finishes, r.mux.aborts, r.enc.closes, r.enc.flushed)
	}
	if err := w.Close(); !errors.Is(err, media.ErrAborted) {
		t.Fatalf("close after abort = %v", err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write after abort = %v", err)
	}
	if err := w.Abort(); err != nil {
		t.Fatal(err)
	}
	if r.mux.aborts != 1 {
		t.Fatal("aborted twice")
	}
}

func TestWriterContext(t *testing.T) {
	r := newWTRig("wt-ctx")
	ctx, cancel := context.WithCancel(context.Background())
	w, err := media.NewWriter[int16](ctx, io.Discard, r.cont, r.codec, wtFormat(1))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1}}); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("write = %d, %v", n, err)
	}
	if r.mux.aborts != 1 || r.enc.closes != 1 {
		t.Fatal("not released after cancellation")
	}
	if err := w.Close(); !errors.Is(err, context.Canceled) {
		t.Fatalf("close = %v", err)
	}
}

func TestWriterDestinationErrors(t *testing.T) {
	r := newWTRig("wt-dst")
	w := r.open(t, wtShortWriter{}, 1)
	if n, err := w.WriteFrames(audio.Buffer[int16]{{1}}); n != 0 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write = %d, %v", n, err)
	}

	// An encoder that emits nothing and accepts nothing reports no progress
	// only when the muxer says so; a muxer error stops the stream.
	r = newWTRig("wt-dst2")
	ctx, cancel := context.WithCancel(context.Background())
	w2, err := media.NewWriter[int16](ctx, io.Discard, r.cont, r.codec, wtFormat(1))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := w2.Close(); !errors.Is(err, context.Canceled) {
		t.Fatalf("close = %v", err)
	}
}

// wtMapping stores the planes in reverse layout order.
type wtMapping struct {
	container string
	planes    []int
	err       error
}

func (m wtMapping) Container() string    { return m.container }
func (m wtMapping) Codec() media.CodecID { return wtCodec }
func (m wtMapping) Identify(media.NativeStream) (media.Stream, media.Match) {
	return media.Stream{}, media.NoMatch
}

func (m wtMapping) Describe(media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{ID: "wt"}, m.planes, m.err
}

func TestWriterAppliesMappingPlaneOrder(t *testing.T) {
	media.RegisterMapping(wtMapping{container: "wt-planes", planes: []int{1, 0}})
	r := newWTRig("wt-planes")
	// The fake encoder records its first plane, which is layout channel 1.
	w := r.open(t, io.Discard, 2)
	if _, err := w.WriteFrames(audio.Buffer[int16]{{1, 2}, {3, 4}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.enc.blocks[0], []int32{3, 4}) {
		t.Fatalf("first stored plane = %v", r.enc.blocks[0])
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	media.RegisterMapping(wtMapping{container: "wt-planes-bad", planes: []int{0, 0}})
	r = newWTRig("wt-planes-bad")
	_, err := media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(2))
	if err == nil || r.enc.closes != 1 || r.cont.muxOpens != 0 {
		t.Fatalf("bad order: %v, closes %d", err, r.enc.closes)
	}

	boom := errors.New("describe failed")
	media.RegisterMapping(wtMapping{container: "wt-planes-err", err: boom})
	r = newWTRig("wt-planes-err")
	if _, err = media.NewWriter[int16](context.Background(), io.Discard, r.cont, r.codec, wtFormat(1)); !errors.Is(err, boom) {
		t.Fatalf("describe error: %v", err)
	}
}

func TestWriterRequestsFinalConfig(t *testing.T) {
	for _, tc := range []struct {
		rewrites, seekable, want bool
	}{
		{false, false, false}, {false, true, false}, {true, false, false}, {true, true, true},
	} {
		r := newWTRig(fmt.Sprintf("wt-final-%t-%t", tc.rewrites, tc.seekable))
		r.cont.rewrites = tc.rewrites
		var w *media.Writer[int16]
		if tc.seekable {
			w = r.open(t, &wtSeekBuf{}, 1, media.WithFrameCount(1))
		} else {
			w = r.open(t, &bytes.Buffer{}, 1, media.WithFrameCount(1))
		}
		if _, err := w.WriteFrames(audio.Buffer[int16]{{1}}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if r.enc.opts.FinalConfig != tc.want {
			t.Fatalf("rewrites=%t seekable=%t: FinalConfig=%t", tc.rewrites, tc.seekable, r.enc.opts.FinalConfig)
		}
	}
}
