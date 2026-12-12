package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// ctxFile is an input bound to a context, as callers are told to pass. It
// implements io.Reader, io.ReaderAt and io.Seeker. Reads fail with the
// context error once the context is done. Seeks always work.
type ctxFile struct {
	ctx context.Context
	r   *bytes.Reader
}

func (f *ctxFile) Read(p []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.r.Read(p)
}

func (f *ctxFile) ReadAt(p []byte, off int64) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.r.ReadAt(p, off)
}

func (f *ctxFile) Seek(offset int64, whence int) (int64, error) { return f.r.Seek(offset, whence) }

// levelsFLAC holds testdata/mono-levels-16000.flac. Its STREAMINFO block
// (RFC 9639 section 8.2) gives 16000 Hz, one channel and 16384 total samples,
// in four blocks of 4096 frames. The README of testdata says the first two
// blocks hold 8192 and the last two hold -24576.
const (
	levelsFrames = 16384
	levelsRate   = 16000
)

func levelsFile(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ctxReadAll(t *testing.T, r audio.Source[int32], chunk int) []int32 {
	t.Helper()
	var out []int32
	dst := audio.NewBuffer[int32](len(r.PCMFormat().Layout), chunk)
	for {
		n, err := r.ReadFrames(dst)
		out = append(out, dst[0][:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("read after %d frames: %v", len(out), err)
		}
	}
}

func TestCtxInputProbe(t *testing.T) {
	b := levelsFile(t)
	want, err := media.Probe(context.Background(), bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	got, err := media.Probe(context.Background(), &ctxFile{context.Background(), bytes.NewReader(b)})
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Streams) != 1 || want.Streams[0].Frames != levelsFrames || want.Streams[0].TimeBase != levelsRate {
		t.Fatalf("plain probe = %+v, want 1 stream of %d frames at %d Hz", want.Streams, levelsFrames, levelsRate)
	}
	if got.Container != want.Container || len(got.Streams) != len(want.Streams) {
		t.Fatalf("probe through ctxFile = %q with %d streams, want %q with %d", got.Container, len(got.Streams), want.Container, len(want.Streams))
	}
	g, w := got.Streams[0], want.Streams[0]
	if g.Codec != w.Codec || g.Frames != w.Frames || g.TimeBase != w.TimeBase || g.NativeID != w.NativeID ||
		g.Format.RateHz != w.Format.RateHz || !slices.Equal(g.Format.Layout, w.Format.Layout) || g.Format.Encoding != w.Format.Encoding {
		t.Errorf("stream through ctxFile = %+v, want %+v", g, w)
	}
}

func TestCtxInputKeepsRandomAccess(t *testing.T) {
	b := levelsFile(t)
	open := func(in io.Reader) media.Reader[int32] {
		r, err := media.NewReader[int32](context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r
	}
	plain := open(bytes.NewReader(b))
	bound := open(&ctxFile{context.Background(), bytes.NewReader(b)})

	frames, ok := bound.(audio.FrameCounter).FrameCount()
	if !ok || frames != levelsFrames {
		t.Fatalf("frame count = %d, %v; want %d", frames, ok, levelsFrames)
	}
	const mid = 6000 // Inside the second block, which holds 8192.
	for name, r := range map[string]media.Reader[int32]{"plain": plain, "ctxFile": bound} {
		seeker, ok := r.(audio.FrameSeeker)
		if !ok {
			t.Fatalf("%s reader cannot seek", name)
		}
		if err := seeker.SeekFrame(mid); err != nil {
			t.Fatalf("%s: seek: %v", name, err)
		}
	}
	want, got := ctxReadAll(t, plain, 1000), ctxReadAll(t, bound, 1000)
	if len(got) != levelsFrames-mid || !slices.Equal(got, want) {
		t.Fatalf("after seeking to %d: %d frames, equal to plain: %v; want %d frames", mid, len(got), slices.Equal(got, want), levelsFrames-mid)
	}
	// Frames 6000 to 8191 hold 8192, and the rest hold -24576 (16-bit
	// samples scaled to 32 bits by the reader, so compare signs and order).
	if got[0] <= 0 || got[len(got)-1] >= 0 {
		t.Errorf("samples after the seek run from %d to %d, want positive then negative", got[0], got[len(got)-1])
	}
	// A seek back to the start also works through the wrapper.
	if err := bound.(audio.FrameSeeker).SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	if all := ctxReadAll(t, bound, 4096); len(all) != levelsFrames {
		t.Errorf("read %d frames after rewinding, want %d", len(all), levelsFrames)
	}
}

func TestCtxInputCanceledInput(t *testing.T) {
	b := levelsFile(t)
	inCtx, cancel := context.WithCancel(context.Background())
	r, err := media.NewReader[int32](context.Background(), &ctxFile{inCtx, bytes.NewReader(b)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	dst := audio.NewBuffer[int32](len(r.PCMFormat().Layout), 1024)
	if n, err := r.ReadFrames(dst); err != nil || n == 0 {
		t.Fatalf("first read = %d, %v", n, err)
	}
	cancel()
	// The fixture is a few dozen bytes, so the first read took all of it
	// into the reader. A seek makes the reader fetch from the input again,
	// which now fails.
	err = r.(audio.FrameSeeker).SeekFrame(8000)
	if err == nil {
		_, err = r.ReadFrames(dst)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("seek and read after the input context was canceled = %v, want context.Canceled", err)
	}
}

func TestCtxInputCanceledReader(t *testing.T) {
	b := levelsFile(t)
	ctx, cancel := context.WithCancel(context.Background())
	r, err := media.NewReader[int32](ctx, &ctxFile{context.Background(), bytes.NewReader(b)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	dst := audio.NewBuffer[int32](len(r.PCMFormat().Layout), 1024)
	if n, err := r.ReadFrames(dst); err != nil || n == 0 {
		t.Fatalf("first read = %d, %v", n, err)
	}
	cancel()
	var last error
	for range levelsFrames {
		if _, last = r.ReadFrames(dst); last != nil {
			break
		}
	}
	if !errors.Is(last, context.Canceled) {
		t.Fatalf("read after the reader context was canceled = %v, want context.Canceled", last)
	}
}
