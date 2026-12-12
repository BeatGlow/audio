package id3_test

import (
	"bytes"
	"context"
	"io"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/id3"
	"github.com/BeatGlow/audio/media/container/mp3"
)

const apicSize = 2 << 20

// synchsafe encodes n as a 28-bit synchsafe integer (ID3v2.4.0 Main
// Structure, section 6.2). It also serves for the tag size field of
// section 3.1, which both versions store the same way.
func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// frameOf builds a frame of the given version. v2.4 stores the frame size
// synchsafe (section 4); v2.3 stores it as a plain big-endian integer
// (v2.3 informal standard, section 3.3).
func frameOf(version byte, id string, body []byte) []byte {
	n := len(body)
	size := synchsafe(n)
	if version == 3 {
		size = []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	}
	out := append([]byte(id), size...)
	out = append(out, 0, 0)
	return append(out, body...)
}

func textBody(s string) []byte { return append([]byte{3}, s...) }

// tagOf builds a tag with a header of section 3.1 and no padding.
func tagOf(version byte, frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	out := []byte{'I', 'D', '3', version, 0, 0}
	out = append(out, synchsafe(len(body))...)
	return append(out, body...)
}

// mp3Frames returns n MPEG-1 Layer III frames at 128 kbit/s and 44.1 kHz
// (ISO/IEC 11172-3, 2.4.1.3): header FF FB 90 00, 144*128000/44100 = 417 bytes.
func mp3Frames(n int) []byte {
	var out []byte
	for range n {
		f := make([]byte, 417)
		copy(f, []byte{0xff, 0xfb, 0x90, 0x00})
		out = append(out, f...)
	}
	return out
}

func mp3Options(t *testing.T, mode media.MetadataMode) media.DemuxOptions {
	var o media.DemuxOptions
	o.Metadata = mode
	o.Open = func(_ context.Context, in media.Input) (media.Demuxer, error) {
		return (mp3.Container{}).NewDemuxer(t.Context(), in, o)
	}
	return o
}

func apicBody(size int) []byte {
	body := []byte("\x00image/png\x00\x03\x00")
	return append(body, make([]byte, size)...)
}

type countingAt struct {
	r io.ReaderAt
	n atomic.Int64
}

func (c *countingAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n.Add(int64(n))
	return n, err
}

func checkTextOnly(t *testing.T, d media.Demuxer, tagLen int) {
	t.Helper()
	m := d.(media.MetadataSource).Metadata()
	if m.Title() != "Before" {
		t.Errorf("title %q, want Before", m.Title())
	}
	if got := m.Artists(); len(got) != 1 || got[0] != "After" {
		t.Errorf("artists %q, want the frame after the APIC", got)
	}
	if len(m.Artwork()) != 0 {
		t.Errorf("%d images, want none", len(m.Artwork()))
	}
	p, err := d.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if p.Offset != int64(tagLen) {
		t.Errorf("first packet at %d, want %d (first MP3 frame)", p.Offset, tagLen)
	}
	if len(p.Data) < 4 || p.Data[0] != 0xff {
		t.Errorf("first packet does not start at a frame header: % x", p.Data[:min(4, len(p.Data))])
	}
}

func TestTextOnlyForwardDoesNotBufferArtwork(t *testing.T) {
	for _, version := range []byte{3, 4} {
		tg := tagOf(version,
			frameOf(version, "TIT2", textBody("Before")),
			frameOf(version, "APIC", apicBody(apicSize)),
			frameOf(version, "TPE1", textBody("After")),
		)
		data := append(tg, mp3Frames(6)...)
		o := mp3Options(t, media.MetadataTextOnly)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		d, err := (id3.Container{}).NewDemuxer(t.Context(), media.Input{Reader: struct{ io.Reader }{bytes.NewReader(data)}, Size: -1}, o)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("v2.%d: %v", version, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 512<<10 {
			t.Errorf("v2.%d: open allocated %d bytes, want well under the %d byte APIC", version, got, apicSize)
		}
		checkTextOnly(t, d, len(tg))
		_ = d.Close()
	}
}

func TestTextOnlyRandomAccessSkipsImageBytes(t *testing.T) {
	for _, version := range []byte{3, 4} {
		tg := tagOf(version,
			frameOf(version, "TIT2", textBody("Before")),
			frameOf(version, "APIC", apicBody(apicSize)),
			frameOf(version, "TPE1", textBody("After")),
		)
		data := append(tg, mp3Frames(6)...)
		at := &countingAt{r: bytes.NewReader(data)}
		o := mp3Options(t, media.MetadataTextOnly)
		d, err := (id3.Container{}).NewDemuxer(t.Context(), media.Input{Reader: io.NewSectionReader(at, 0, int64(len(data))), At: at, Size: int64(len(data))}, o)
		if err != nil {
			t.Fatalf("v2.%d: %v", version, err)
		}
		if n := at.n.Load(); n >= apicSize {
			t.Errorf("v2.%d: read %d bytes while opening, want fewer than the %d byte APIC", version, n, apicSize)
		}
		checkTextOnly(t, d, len(tg))
		_ = d.Close()
	}
}

// A tag close to the 16 MiB limit of the tag parser gives its text on
// forward-only input without being held in memory. The parser rejects tags
// above 16 MiB, so text-only mode cannot recover those.
func TestTextOnlyForwardLargeTag(t *testing.T) {
	const version = 4
	tg := tagOf(version,
		frameOf(version, "TIT2", textBody("Before")),
		frameOf(version, "APIC", apicBody(15<<20)),
		frameOf(version, "TPE1", textBody("After")),
	)
	data := append(tg, mp3Frames(6)...)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	d, err := (id3.Container{}).NewDemuxer(t.Context(), media.Input{Reader: struct{ io.Reader }{bytes.NewReader(data)}, Size: -1}, mp3Options(t, media.MetadataTextOnly))
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if got := after.TotalAlloc - before.TotalAlloc; got > 512<<10 {
		t.Errorf("open allocated %d bytes for a 15 MiB image", got)
	}
	checkTextOnly(t, d, len(tg))
}
