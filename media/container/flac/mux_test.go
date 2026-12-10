package flac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
	"github.com/BeatGlow/audio/tag"
)

// finalStream encodes a short signal and returns the encoder's streams and
// packets, for driving the muxer by hand.
func finalStream(t testing.TB) (before, final media.Stream, packets [][]byte) {
	t.Helper()
	f := signedFormat(44100, audio.StereoLayout, 16)
	c, _ := media.LookupCodec(flac.CodecFLAC)
	enc, err := c.(media.EncodeCodec).NewEncoder(t.Context(), f, media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	before = enc.Stream()
	emit := func(p media.Packet) error { packets = append(packets, bytes.Clone(p.Data)); return nil }
	if err := enc.Encode(signal(f, 6000), emit); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return before, enc.Stream(), packets
}

func TestMuxerLifecycle(t *testing.T) {
	before, final, packets := finalStream(t)
	newMux := func(w io.Writer) media.Muxer {
		m, err := flac.Container{}.NewMuxer(t.Context(), w, media.MuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Run("complete file", func(t *testing.T) {
		out := &memFile{}
		m := newMux(out)
		if i, err := m.AddStream(before); i != 0 || err != nil {
			t.Fatal(i, err)
		}
		for _, p := range packets {
			if err := m.WritePacket(media.Packet{Data: p}); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Finish([]media.Stream{final}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.buf[8:42], final.Config) {
			t.Error("STREAMINFO is not the final one")
		}
		if out.pos != int64(len(out.buf)) {
			t.Error("the destination is not left at the end")
		}
		if err := m.Finish([]media.Stream{final}); err == nil {
			t.Error("a second Finish succeeded")
		}
		if err := m.WritePacket(media.Packet{Data: packets[0]}); err == nil {
			t.Error("a write after Finish succeeded")
		}
	})

	t.Run("forward-only keeps the first STREAMINFO", func(t *testing.T) {
		var out bytes.Buffer
		m := newMux(struct{ io.Writer }{&out})
		if _, err := m.AddStream(before); err != nil {
			t.Fatal(err)
		}
		for _, p := range packets {
			_ = m.WritePacket(media.Packet{Data: p})
		}
		// Finish needs nothing from the final stream here.
		if err := m.Finish(nil); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes()[8:42], before.Config) {
			t.Error("STREAMINFO changed")
		}
	})

	t.Run("seekable output needs the final stream", func(t *testing.T) {
		m := newMux(&memFile{})
		if _, err := m.AddStream(before); err != nil {
			t.Fatal(err)
		}
		if err := m.Finish(nil); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("Finish without a stream: %v", err)
		}
		m = newMux(&memFile{})
		_, _ = m.AddStream(before)
		short := final
		short.Config = final.Config[:30]
		if err := m.Finish([]media.Stream{short}); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("Finish with a short Config: %v", err)
		}
	})

	t.Run("misuse", func(t *testing.T) {
		m := newMux(&memFile{})
		if err := m.WritePacket(media.Packet{Data: packets[0]}); err == nil {
			t.Error("write before AddStream succeeded")
		}
		if err := m.Finish(nil); err == nil {
			t.Error("Finish before AddStream succeeded")
		}
		if _, err := m.AddStream(before); err != nil {
			t.Fatal(err)
		}
		if _, err := m.AddStream(before); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("second stream: %v", err)
		}
		if err := m.WritePacket(media.Packet{Stream: 1, Data: packets[0]}); err == nil {
			t.Error("write to stream 1 succeeded")
		}
		if err := m.Abort(); err != nil {
			t.Error(err)
		}
		if err := m.WritePacket(media.Packet{Data: packets[0]}); err == nil {
			t.Error("write after Abort succeeded")
		}
	})

	t.Run("wrong streams", func(t *testing.T) {
		for name, mutate := range map[string]func(*media.Stream){
			"codec":  func(s *media.Stream) { s.Codec = "pcm-s16le" },
			"config": func(s *media.Stream) { s.Config = s.Config[:10] },
			"float":  func(s *media.Stream) { s.Format.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 16} },
			"layout": func(s *media.Stream) { s.Format.Layout = audio.MonoLayout },
			"wide":   func(s *media.Stream) { s.Format.Layout = audio.Layout{audio.FrontLeft, audio.WideFrontLeft} },
		} {
			s := before
			s.Config = bytes.Clone(before.Config)
			s.Format = before.Format.Clone()
			mutate(&s)
			out := &memFile{}
			if _, err := newMux(out).AddStream(s); err == nil || len(out.buf) != 0 {
				t.Errorf("%s: error %v, %d bytes written", name, err, len(out.buf))
			}
		}
	})
}

type failingWriter struct {
	budget int
	err    error
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.budget < len(p) {
		n := w.budget
		w.budget = 0
		if w.err != nil {
			return n, w.err
		}
		return n, nil // A short write without an error.
	}
	w.budget -= len(p)
	return len(p), nil
}

func TestWriteErrors(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 6000)
	boom := errors.New("boom")
	for _, budget := range []int{0, 10, 41, 42, 100, 3000} {
		for _, err := range []error{boom, nil} {
			nerr := newEncode(t.Context(), &failingWriter{budget, err}, f, in, media.WithFrameCount(6000))
			if nerr == nil {
				t.Fatalf("budget %d: no error", budget)
			}
			if err != nil && !errors.Is(nerr, boom) || err == nil && !errors.Is(nerr, io.ErrShortWrite) {
				t.Errorf("budget %d: error %v", budget, nerr)
			}
		}
	}
}

// hugeOrigin reports a position no STREAMINFO can follow.
type hugeOrigin struct{ memFile }

func (h *hugeOrigin) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekCurrent && offset == 0 {
		return math.MaxInt64 - 10, nil
	}
	return h.memFile.Seek(offset, whence)
}

func TestMuxerChecksOrigin(t *testing.T) {
	_, nerr := flac.Container{}.NewMuxer(t.Context(), &hugeOrigin{}, media.MuxOptions{})
	if !errors.Is(nerr, media.ErrSeekRequired) {
		t.Errorf("error %v", nerr)
	}
}

func TestStrictMetadata(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 100)
	open := func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader([]byte("data"))), nil
	}
	for name, m := range map[string]tag.Metadata{
		"bad mime":    tag.NewMetadata(nil, []tag.Artwork{tag.NewArtwork("text/plain", tag.ArtworkFront, "", 4, open)}),
		"empty":       tag.NewMetadata(nil, []tag.Artwork{tag.NewArtwork("image/png", tag.ArtworkFront, "", 0, open)}),
		"wrong size":  tag.NewMetadata(nil, []tag.Artwork{tag.NewArtwork("image/png", tag.ArtworkFront, "", 9, open)}),
		"text":        testMetadata(),
		"no metadata": {},
	} {
		for _, strict := range []bool{false, true} {
			no := []media.WriterOption{media.WithMetadata(m)}
			if strict {
				no = append(no, media.WithStrictMetadata())
			}
			nerr := newEncode(t.Context(), &memFile{}, f, in, no...)
			switch {
			case name == "wrong size":
				if nerr == nil {
					t.Errorf("%s strict %v: accepted", name, strict)
				}
			case strict && name != "text" && name != "no metadata":
				if !errors.Is(nerr, media.ErrUnsupportedOption) {
					t.Errorf("%s strict: error %v", name, nerr)
				}
			case nerr != nil:
				t.Errorf("%s strict %v: error %v", name, strict, nerr)
			}
		}
	}
}

func TestMuxerNilContext(t *testing.T) {
	//nolint:staticcheck // A nil context is the case under test.
	if _, err := (flac.Container{}).NewMuxer(nil, &memFile{}, media.MuxOptions{}); !errors.Is(err, audio.ErrNilContext) {
		t.Errorf("nil context: %v", err)
	}
}
