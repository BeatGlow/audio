package ogg_test

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ogg"
)

// TestFixtures reads every Ogg fixture: format, frame count, metadata,
// forward-only reads and seeks.
func TestFixtures(t *testing.T) {
	t.Run("flac-stereo-24.oga", func(t *testing.T) { checkFixture[int32](t, "flac-stereo-24.oga", ogg.CodecFLAC, 0) })
	t.Run("opus-stereo.opus", func(t *testing.T) { checkFixture[float32](t, "opus-stereo.opus", ogg.CodecOpus, 120) })
	t.Run("vorbis-stereo.ogg", func(t *testing.T) { checkFixture[int32](t, "vorbis-stereo.ogg", ogg.CodecVorbis, -1) })
	t.Run("vorbis-51.ogg", func(t *testing.T) { checkFixture[int32](t, "vorbis-51.ogg", ogg.CodecVorbis, -1) })
}

func checkFixture[T audio.Sample](t *testing.T, name string, codec media.CodecID, preSkip int64) {
	file := readFixture(t, name)
	ctx := t.Context()
	cur, err := media.NewReader[T](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	defer func() { _ = cur.Close() }()

	info, err := media.Probe(ctx, bytes.NewReader(file))
	if err != nil || info.Container != ogg.Name || len(info.Streams) != 1 {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	s := info.Streams[0]
	if s.Codec != codec || s.TimeBase != cur.PCMFormat().RateHz && codec != ogg.CodecOpus {
		t.Fatalf("stream = %+v", s)
	}
	if preSkip >= 0 && s.PreSkip != preSkip {
		t.Errorf("pre-skip = %d, want %d", s.PreSkip, preSkip)
	}
	sameMetadata(t, info.Metadata, cur.Metadata())

	full := drain[T](t, cur, 1237)
	if n, ok := any(cur).(audio.FrameCounter).FrameCount(); !ok || n != int64(full.Frames()) {
		t.Errorf("frame count = %d/%v, decoded %d", n, ok, full.Frames())
	}

	// Forward-only input decodes the same, with no seeking.
	for _, in := range []io.Reader{forwardOnly(file), iotest.HalfReader(forwardOnly(file)), iotest.OneByteReader(bytes.NewReader(file))} {
		fwd, err := media.NewReader[T](ctx, in)
		if err != nil {
			t.Fatalf("forward-only reader: %v", err)
		}
		if _, ok := fwd.(audio.FrameSeeker); ok {
			t.Error("forward-only reader can seek")
		}
		if got := drain[T](t, fwd, 999); !equalBuffers(got, full) {
			t.Errorf("forward-only PCM differs: %d frames, want %d", got.Frames(), full.Frames())
		}
		_ = fwd.Close()
	}

	// Seeks, backward and forward, against the same range of the full decode.
	seeker, ok := any(cur).(audio.FrameSeeker)
	if !ok {
		t.Fatal("reader cannot seek")
	}
	nf := int64(full.Frames())
	targets := []int64{0, 1, 959, 960, 1023, 1024, 4095, 4096, 5000, nf / 2, nf - 1, nf, 3, nf / 3, 0, nf - 2000, 7}
	seeks := 0
	for _, chunk := range []int{1, 100, 5000} {
		for _, at := range targets {
			if at < 0 || at > nf {
				continue
			}
			if err := seeker.SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			got, err := readSome(cur, chunk)
			if err != nil && err != io.EOF {
				t.Fatalf("read after seek %d: %v", at, err)
			}
			want := slice(full, int(at), int(at)+got.Frames())
			if !closeBuffers(got, want) {
				t.Fatalf("seek %d chunk %d: PCM differs from the full decode", at, chunk)
			}
			if got.Frames() < min(chunk, int(nf-at)) && err == nil {
				t.Fatalf("seek %d: short read of %d frames", at, got.Frames())
			}
			seeks++
		}
	}
	if err := seeker.SeekFrame(nf + 1); err == nil {
		t.Error("seek past the end succeeded")
	}
	t.Logf("%d frames, %d seeks", nf, seeks)
}

// TestTiming checks the packet times against the page granules: the end of
// each page's last packet is its End, and the packets before it add up.
func TestTiming(t *testing.T) {
	for _, name := range []string{"flac-stereo-24.oga", "opus-stereo.opus", "vorbis-stereo.ogg", "vorbis-51.ogg"} {
		t.Run(name, func(t *testing.T) {
			file := readFixture(t, name)
			d, err := ogg.Container{}.NewDemuxer(t.Context(), media.Input{Reader: forwardOnly(file), Size: -1}, media.DemuxOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var next, pages, packets int64
			for {
				p, err := d.ReadPacket()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				packets++
				if p.PTS == media.NoTime || p.Duration == media.NoTime {
					t.Fatalf("packet %d has no time", packets)
				}
				if p.PTS != next {
					t.Fatalf("packet %d PTS = %d, want %d", packets, p.PTS, next)
				}
				next += p.Duration
				if p.TrimEnd < 0 || p.TrimEnd > p.Duration {
					t.Fatalf("packet %d trim %d, duration %d", packets, p.TrimEnd, p.Duration)
				}
				if p.End != media.NoTime {
					pages++
					if p.End != next-p.TrimEnd {
						t.Fatalf("packet %d end = %d, computed %d", packets, p.End, next-p.TrimEnd)
					}
				}
				if !p.Sync || p.Offset < 0 {
					t.Fatalf("packet %d: sync %v offset %d", packets, p.Sync, p.Offset)
				}
			}
			t.Logf("%d packets on %d pages, %d ticks", packets, pages, next)
		})
	}
}

// TestStreams checks the stream a link gives.
func TestStreams(t *testing.T) {
	cases := []struct {
		file, native string
		codec        media.CodecID
		rate, ch     int
	}{
		{"flac-stereo-24.oga", ogg.NativeFLAC, ogg.CodecFLAC, 44100, 2},
		{"opus-stereo.opus", ogg.NativeOpus, ogg.CodecOpus, 48000, 2},
		{"vorbis-stereo.ogg", ogg.NativeVorbis, ogg.CodecVorbis, 48000, 2},
		{"vorbis-51.ogg", ogg.NativeVorbis, ogg.CodecVorbis, 48000, 6},
	}
	for _, c := range cases {
		info, err := media.Probe(t.Context(), bytes.NewReader(readFixture(t, c.file)))
		if err != nil {
			t.Fatal(err)
		}
		s := info.Streams[0]
		if s.Codec != c.codec || s.NativeID != c.native || s.Format.RateHz != c.rate || len(s.Format.Layout) != c.ch || len(s.Config) == 0 {
			t.Errorf("%s: stream %+v", c.file, s)
		}
		if c.codec == ogg.CodecOpus && (string(s.Config[:8]) != "OpusHead" || s.TimeBase != 48000) {
			t.Errorf("%s: opus config %q", c.file, s.Config)
		}
	}
}

// closeBuffers compares planes exactly for integers. A float decoder that
// starts at a seek target after its pre-roll has not converged to the last
// bit of a linear decode, so floats compare within 1e-3.
func closeBuffers[T audio.Sample](a, b audio.Buffer[T]) bool { return closeWithin(a, b, 1e-3) }

func closeWithin[T audio.Sample](a, b audio.Buffer[T], tolerance float64) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			d := float64(a[ch][i]) - float64(b[ch][i])
			if d < 0 {
				d = -d
			}
			var zero T
			limit := 0.0
			if _, ok := any(zero).(float32); ok {
				limit = tolerance
			}
			if d > limit {
				return false
			}
		}
	}
	return true
}
