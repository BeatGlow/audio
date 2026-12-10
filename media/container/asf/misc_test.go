package asf_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/asf"
)

func id3Frame(id, text string) []byte {
	body := append([]byte{0}, text...)
	frame := append([]byte(id), 0, 0, 0, byte(len(body)), 0, 0)
	return append(frame, body...)
}

// id3Prefix is an ID3v2.3 tag with a title and an artist.
func id3Prefix() []byte {
	frames := append(id3Frame("TIT2", "Leading title"), id3Frame("TPE1", "Leading artist")...)
	n := len(frames)
	head := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21 & 127), byte(n >> 14 & 127), byte(n >> 7 & 127), byte(n & 127)}
	return append(head, frames...)
}

// TestLeadingID3 reads files that start with an ID3v2 tag.
func TestLeadingID3(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := append(id3Prefix(), readFixture(t, name)...)
		t.Run(name, func(t *testing.T) {
			if name == "wma-pro-low-rate" {
				if _, err := media.NewReader[float32](t.Context(), bytes.NewReader(data)); err == nil {
					t.Fatal("opened")
				}
				return
			}
			b, berr := run(t, data, false, openNew[float32])
			if berr != nil {
				t.Fatal(berr)
			}
			plain, err := run(t, readFixture(t, name), false, openNew[float32])
			if err != nil || !b.format.Equal(plain.format) || !sameBlocks(plain.pcm, b.pcm) || class(plain.end) != class(b.end) {
				t.Fatalf("decoded audio differs: %v", err)
			}
			if len(b.meta.SourceTags()) != len(plain.meta.SourceTags())+2 {
				t.Fatalf("%d tags, want the file's %d and the leading tag's 2", len(b.meta.SourceTags()), len(plain.meta.SourceTags()))
			}
		})
	}
}

// TestSeekWithLeadingID3 seeks through the id3 container's demuxer.
func TestSeekWithLeadingID3(t *testing.T) {
	defer asf.SetSpacing(1)()
	data := append(id3Prefix(), readFixture(t, "wma-standard-v2")...)
	checkSeeks[float32](t, data)
}

func TestProbe(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		info, err := media.Probe(t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if info.Container != "asf" || len(info.Streams) != 1 || info.Streams[0].Codec != "wma" || len(info.Metadata.SourceTags()) == 0 {
			t.Errorf("%s: info = %+v", name, info)
		}
	}
	cut := readFixture(t, "wma-standard-v2")[:20]
	if ok, err := (asf.Container{}).Probe(t.Context(), bytes.NewReader(cut), int64(len(cut))); ok || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("probe of a cut-short header = %v, %v; want false and an unexpected EOF", ok, err)
	}
	for _, data := range [][]byte{nil, []byte("not an asf file at all, only text, of some length")} {
		ok, err := (asf.Container{}).Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if ok || err != nil {
			t.Errorf("probe of %d bytes = %v, %v", len(data), ok, err)
		}
	}
}

func TestMapping(t *testing.T) {
	for _, name := range fixtureNames(t) {
		d := newDemuxer(t, readFixture(t, name), media.DemuxOptions{})
		s := d.Streams()[0]
		var m media.Mapping
		for _, c := range media.Mappings("asf") {
			if c.Codec() == "wma" {
				m = c
			}
		}
		if m == nil {
			t.Fatal("no mapping")
		}
		n, planes, err := m.Describe(s)
		if err != nil || planes != nil || n.ID != s.NativeID {
			t.Fatalf("%s: Describe = %+v, %v, %v", name, n, planes, err)
		}
		back, match := m.Identify(n)
		if match != media.Matched || back.NativeID != s.NativeID || !bytes.Equal(back.Config, s.Config) || back.TimeBase != s.TimeBase || !back.Format.Equal(s.Format) {
			t.Fatalf("%s: Identify = %+v, %v", name, back, match)
		}
	}
	m := media.Mappings("asf")[0]
	if _, _, err := m.Describe(media.Stream{Codec: "flac"}); err == nil {
		t.Error("described a FLAC stream")
	}
	if _, match := m.Identify(media.NativeStream{ID: "0x0161", Headers: [][]byte{make([]byte, 18)}}); match != media.NoMatch {
		t.Error("identified a zero format tag")
	}
	if _, match := m.Identify(media.NativeStream{ID: "0x0161"}); match != media.NoMatch {
		t.Error("identified without a header")
	}
}

// TestCancel checks that a cancelled context stops the reader, the seek and
// the length count.
func TestCancel(t *testing.T) {
	data := readFixture(t, "wma-standard-v2")
	ctx, cancel := context.WithCancel(t.Context())
	r, err := media.NewReader[float32](ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cancel()
	buf := audio.Buffer[float32]{make([]float32, 64), make([]float32, 64)}
	if _, err := r.ReadFrames(buf); class(err) != "canceled" {
		t.Errorf("read: %v", err)
	}
	if err := r.(audio.FrameSeeker).SeekFrame(10); class(err) != "canceled" {
		t.Errorf("seek: %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	d, err := (asf.Container{}).NewDemuxer(ctx, input(data), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, ok := d.(media.StreamLengther).StreamLength(0); ok {
		t.Error("length after cancel")
	}
	if _, err := d.(media.PacketSeeker).SeekPacket(0, 5); class(err) != "canceled" {
		t.Errorf("SeekPacket: %v", err)
	}
	if _, err := d.ReadPacket(); class(err) != "canceled" {
		t.Errorf("ReadPacket: %v", err)
	}
}

func isLossless(name string) bool { return strings.HasPrefix(name, "wma-lossless") }

// TestCorruption flips bits of every fixture and checks that the reader
// opens, decodes and ends without panicking.
func TestCorruption(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	tried := 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			for range 40 {
				bad := bytes.Clone(data)
				for range 1 + rng.IntN(3) {
					bad[rng.IntN(len(bad))] ^= byte(1 << rng.IntN(8))
				}
				if isLossless(name) {
					_, _ = run(t, bad, false, openNew[int32])
				} else {
					_, _ = run(t, bad, false, openNew[float32])
				}
				tried++
			}
		})
	}
	t.Logf("%d corrupted files", tried)
}
