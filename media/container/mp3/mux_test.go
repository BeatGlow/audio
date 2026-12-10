package mp3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	mp3core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp3"
	"github.com/BeatGlow/audio/tag"
)

var mp3Stream = media.Stream{Codec: "mp3", Format: floatFormat(44100, 1), TimeBase: 44100, PreSkip: 1057, Frames: media.NoTime}

func frames(n int) [][]byte {
	var out [][]byte
	for range n {
		out = append(out, untagged(1))
	}
	return out
}

func TestMuxerNeedsSeekOrCount(t *testing.T) {
	var fwd bytes.Buffer
	_, err := (mp3.Container{}).NewMuxer(t.Context(), struct{ io.Writer }{&fwd}, media.MuxOptions{})
	if !errors.Is(err, media.ErrSeekRequired) || fwd.Len() != 0 {
		t.Fatalf("forward-only without a count: %v, %d bytes", err, fwd.Len())
	}
	if _, err := (mp3.Container{}).NewMuxer(t.Context(), struct{ io.Writer }{&fwd}, media.MuxOptions{FramesKnown: true, Frames: 100}); err != nil {
		t.Fatalf("forward-only with a count: %v", err)
	}
	if _, err := (mp3.Container{}).NewMuxer(nil, &memFile{}, media.MuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Fatalf("nil context: %v", err)
	}
}

func TestMuxerContract(t *testing.T) {
	newMux := func(t *testing.T, o media.MuxOptions) (media.Muxer, *memFile) {
		var out memFile
		m, err := (mp3.Container{}).NewMuxer(t.Context(), &out, o)
		if err != nil {
			t.Fatal(err)
		}
		return m, &out
	}
	t.Run("before AddStream", func(t *testing.T) {
		m, _ := newMux(t, media.MuxOptions{})
		if err := m.WritePacket(media.Packet{Data: untagged(1)}); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("write: %v", err)
		}
		if err := m.Finish(nil); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("finish: %v", err)
		}
	})
	t.Run("one stream of codec mp3", func(t *testing.T) {
		m, _ := newMux(t, media.MuxOptions{})
		if _, err := m.AddStream(media.Stream{Codec: "flac"}); !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("flac: %v", err)
		}
		if i, err := m.AddStream(mp3Stream); err != nil || i != 0 {
			t.Fatalf("add: %d, %v", i, err)
		}
		if _, err := m.AddStream(mp3Stream); !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("second stream: %v", err)
		}
		if err := m.WritePacket(media.Packet{Stream: 1, Data: untagged(1)}); !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("stream 1: %v", err)
		}
	})
	t.Run("bad packets", func(t *testing.T) {
		m, out := newMux(t, media.MuxOptions{})
		if _, err := m.AddStream(mp3Stream); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{
			"empty":     nil,
			"not frame": bytes.Repeat([]byte{1}, 417),
			"short":     untagged(1)[:300],
			"long":      append(untagged(1), 0),
		} {
			if err := m.WritePacket(media.Packet{Data: data}); !errors.Is(err, mp3core.ErrCorruptStream) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if len(out.buf) != 0 {
			t.Errorf("%d bytes written for bad packets", len(out.buf))
		}
	})
	t.Run("abort writes nothing more", func(t *testing.T) {
		m, out := newMux(t, media.MuxOptions{})
		_, _ = m.AddStream(mp3Stream)
		if err := m.WritePacket(media.Packet{Data: untagged(1)}); err != nil {
			t.Fatal(err)
		}
		n := len(out.buf)
		if err := m.Abort(); err != nil {
			t.Fatal(err)
		}
		if err := m.WritePacket(media.Packet{Data: untagged(1)}); !errors.Is(err, io.ErrClosedPipe) || len(out.buf) != n {
			t.Fatalf("write after abort: %v, %d bytes", err, len(out.buf)-n)
		}
	})
	t.Run("no packets writes nothing", func(t *testing.T) {
		m, out := newMux(t, media.MuxOptions{Metadata: titled("Empty")})
		_, _ = m.AddStream(mp3Stream)
		if err := m.Finish([]media.Stream{mp3Stream}); err != nil || len(out.buf) != 0 {
			t.Fatalf("finish: %v, %d bytes", err, len(out.buf))
		}
	})
	t.Run("frames too small for an Info tag", func(t *testing.T) {
		// MPEG-2.5 stereo at 8 kb/s and 8 kHz makes 72-byte frames.
		frame := make([]byte, 72)
		copy(frame, "\xff\xe3\x18\x00")
		m, out := newMux(t, media.MuxOptions{})
		s := mp3Stream
		s.Format = floatFormat(8000, 2)
		_, _ = m.AddStream(s)
		for range 3 {
			if err := m.WritePacket(media.Packet{Data: frame}); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Finish([]media.Stream{s}); err != nil || !bytes.Equal(out.buf, bytes.Repeat(frame, 3)) {
			t.Fatalf("finish: %v, %d bytes", err, len(out.buf))
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var out memFile
		m, err := (mp3.Container{}).NewMuxer(ctx, &out, media.MuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.AddStream(mp3Stream)
		cancel()
		if err := m.WritePacket(media.Packet{Data: untagged(1)}); !errors.Is(err, context.Canceled) {
			t.Fatalf("write: %v", err)
		}
	})
	t.Run("strict metadata", func(t *testing.T) {
		m, _ := newMux(t, media.MuxOptions{Strict: true, Metadata: tag.NewMetadata([]tag.SourceTag{{Key: tag.NowPlaying, Values: []string{"x"}, Scope: tag.ScopeStream}}, nil)})
		if _, err := m.AddStream(mp3Stream); !errors.Is(err, media.ErrUnsupportedOption) {
			t.Fatalf("add: %v", err)
		}
	})
	t.Run("declared count that the packets do not meet", func(t *testing.T) {
		var fwd bytes.Buffer
		m, err := (mp3.Container{}).NewMuxer(t.Context(), struct{ io.Writer }{&fwd}, media.MuxOptions{FramesKnown: true, Frames: 5000})
		if err != nil {
			t.Fatal(err)
		}
		s := mp3Stream
		s.Frames = 5000
		_, _ = m.AddStream(s)
		for _, f := range frames(3) {
			if err := m.WritePacket(media.Packet{Data: f}); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Finish([]media.Stream{s}); !errors.Is(err, media.ErrFrameCount) {
			t.Fatalf("finish: %v", err)
		}
	})
}

// transmux copies the packets of a file into a new file through the muxer
// and reads the result back.
func TestTransmuxKeepsTheAudio(t *testing.T) {
	all := append(repoFixtures(t), isoFixtures(t)...)
	all = append(all,
		fixture{"lame stereo", encoded(t, 44100, 2, 128, 20000)},
		fixture{"lame mono", encoded(t, 48000, 1, 64, 12345)},
		fixture{"untagged", untagged(40)},
	)
	for _, f := range all {
		t.Run(f.name, func(t *testing.T) {
			src := stripTag(f.data)
			d := openDemuxer(t, randomInput(src))
			s := d.Streams()[0]
			var out memFile
			m, err := (mp3.Container{}).NewMuxer(t.Context(), &out, media.MuxOptions{Metadata: titled("Copy")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.AddStream(s); err != nil {
				t.Fatal(err)
			}
			vbr := false
			packets := readAllPackets(t, d)
			for _, p := range packets {
				p.Data = p.data
				if err := m.WritePacket(p.Packet); err != nil {
					t.Fatal(err)
				}
				if p.data[2]>>4 != packets[0].data[2]>>4 {
					vbr = true
				}
			}
			final := s
			if err := m.Finish([]media.Stream{final}); err != nil {
				t.Fatal(err)
			}
			// A constant bitrate gets an Info frame, a variable one Xing.
			head := out.buf[:min(len(out.buf), 1000)]
			name := "Info"
			if vbr {
				name = "Xing"
			}
			if !bytes.Contains(head, []byte(name)) {
				t.Errorf("no %s tag, vbr=%v", name, vbr)
			}
			want, err := openNew[float32](t.Context(), bytes.NewReader(f.data))
			if err != nil {
				t.Fatal(err)
			}
			wantPCM, wantErr := drain(want, len(want.PCMFormat().Layout))
			got, err := openNew[float32](t.Context(), bytes.NewReader(out.buf))
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata().Title() != "Copy" {
				t.Errorf("title %q", got.Metadata().Title())
			}
			gotPCM, gotErr := drain(got, len(got.PCMFormat().Layout))
			if endClass(wantErr) != endClass(gotErr) {
				t.Fatalf("ends %v, %v", wantErr, gotErr)
			}
			if !sameBlocks(wantPCM, gotPCM) {
				t.Fatalf("PCM differs: %d frames, want %d", len(gotPCM[0]), len(wantPCM[0]))
			}
			if c, ok := got.(audio.FrameCounter); !ok {
				t.Error("the copy has no length")
			} else if cw, _ := want.(audio.FrameCounter).FrameCount(); true {
				if cg, known := c.FrameCount(); !known || cg != cw {
					t.Errorf("length %d/%v, want %d", cg, known, cw)
				}
			}
		})
	}
}
