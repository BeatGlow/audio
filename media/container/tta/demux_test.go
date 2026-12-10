package tta_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func TestFFmpegFixtures(t *testing.T) {
	names, sums := fixtureHashes(t)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data := readFile(t, name+".tta")
			for _, forward := range []bool{false, true} {
				var r io.Reader = bytes.NewReader(data)
				if forward {
					r = onlyReader{r}
				}
				f, p, err := planes(t, r)
				if err != nil {
					t.Fatalf("forward=%v: %v", forward, err)
				}
				if got := pcmHash(p, f.Encoding.Bits); got != sums[name] {
					t.Errorf("forward=%v: PCM hash %s, want %s", forward, got, sums[name])
				}
			}
		})
	}
}

func TestProbeAndStream(t *testing.T) {
	data := readFile(t, "six-24-1001.tta")
	info, err := media.Probe(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "tta" || len(info.Streams) != 1 {
		t.Fatalf("probe = %+v", info)
	}
	s := info.Streams[0]
	want := audio.Format{RateHz: 48000, Layout: audio.LayoutFromMask(6, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	if s.Codec != "tta" || s.NativeID != "TTA1" || s.Frames != 1001 || s.TimeBase != 48000 ||
		s.Format.RateHz != want.RateHz || len(s.Format.Layout) != 6 || s.Format.Encoding != want.Encoding {
		t.Errorf("stream = %+v", s)
	}
	if !bytes.Equal(s.Config, data[:22]) {
		t.Errorf("config = %x", s.Config)
	}
}

func TestSeek(t *testing.T) {
	for _, name := range []string{"stereo-16-92161", "six-16-50157", "mono-24-7777"} {
		t.Run(name, func(t *testing.T) {
			data := readFile(t, name+".tta")
			_, all, err := planes(t, bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			total := int64(len(all[0]))
			rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rd.Close() }()
			if n, ok := rd.(audio.FrameCounter).FrameCount(); !ok || n != total {
				t.Fatalf("FrameCount = %d, %v, want %d", n, ok, total)
			}
			seeker := rd.(audio.FrameSeeker)
			for _, at := range []int64{0, 1, 1000, 46079, 46080, 46081, total - 1, total - 5000, 3} {
				if at < 0 || at >= total {
					continue
				}
				if err := seeker.SeekFrame(at); err != nil {
					t.Fatalf("seek %d: %v", at, err)
				}
				buf := make(audio.Buffer[int32], len(all))
				for c := range buf {
					buf[c] = make([]int32, 100)
				}
				n, err := rd.ReadFrames(buf)
				if err != nil && !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				for c := range buf {
					want := all[c][at:min(at+int64(n), total)]
					if !equalPlanes([][]int32{buf[c][:n]}, [][]int32{want}) {
						t.Fatalf("seek %d channel %d: samples differ", at, c)
					}
				}
				if n == 0 {
					t.Fatalf("seek %d read nothing", at)
				}
			}
			if err := seeker.SeekFrame(total); err != nil {
				t.Fatalf("seek to the end: %v", err)
			}
		})
	}
}
