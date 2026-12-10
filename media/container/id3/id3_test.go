package id3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/pcm"
	"github.com/BeatGlow/audio/media/container/id3"
	"github.com/BeatGlow/audio/media/container/wave"
	"github.com/BeatGlow/audio/tag"
)

var _ = id3.Name

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

type memFile struct {
	buf []byte
	pos int64
}

func (m *memFile) Write(p []byte) (int, error) {
	if end := m.pos + int64(len(p)); end > int64(len(m.buf)) {
		m.buf = append(m.buf, make([]byte, end-int64(len(m.buf)))...)
	}
	copy(m.buf[m.pos:], p)
	m.pos += int64(len(p))
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += m.pos
	case io.SeekEnd:
		off += int64(len(m.buf))
	}
	m.pos = off
	return off, nil
}

var pcm16 = audio.Format{
	RateHz: 8000, Layout: audio.StereoLayout,
	Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
}

// waveFile writes frames of a ramp as a WAVE file.
func waveFile(t testing.TB, m tag.Metadata) ([]byte, audio.Buffer[int32]) {
	t.Helper()
	pcm := audio.Buffer[int32]{make([]int32, 5000), make([]int32, 5000)}
	for i := range pcm[0] {
		pcm[0][i], pcm[1][i] = int32(i%30000), int32(-i%30000)
	}
	var out memFile
	codec, _ := media.LookupCodec("pcm-s16le")
	w, err := media.NewWriter[int32](t.Context(), &out, wave.Container{}, codec.(media.EncodeCodec), pcm16,
		media.WithFrameCount(5000), media.WithMetadata(m))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteFrames(pcm); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.buf, pcm
}

func id3Tag(id string, data []byte) []byte {
	frame := append([]byte(id), 0, 0, 0, byte(len(data)), 0, 0)
	frame = append(frame, data...)
	return append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frame))}, frame...)
}

func id3Text(id, value string) []byte { return id3Tag(id, append([]byte{3}, value...)) }

type reading struct {
	name  string
	input func(data []byte) io.Reader
}

var readings = []reading{
	{"random access", func(d []byte) io.Reader { return bytes.NewReader(d) }},
	{"forward only", func(d []byte) io.Reader { return onlyReader{bytes.NewReader(d)} }},
}

func readAll(t *testing.T, r media.Reader[int32]) audio.Buffer[int32] {
	t.Helper()
	out := audio.Buffer[int32]{nil, nil}
	buf := audio.Buffer[int32]{make([]int32, 777), make([]int32, 777)}
	for {
		n, err := r.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLeadingTagsSupplementPayloadMetadata(t *testing.T) {
	native := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Artists, Values: []string{"Payload artist"}, Scope: tag.ScopeTrack},
	}, nil)
	wav, pcm := waveFile(t, native)
	picture := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	data := bytes.Join([][]byte{
		id3Text("TPE1", "Leading artist"),
		id3Text("TALB", "Leading album"),
		id3Tag("APIC", append([]byte("\x03image/png\x00\x03cover\x00"), picture...)),
		wav,
	}, nil)
	for _, rd := range readings {
		t.Run(rd.name, func(t *testing.T) {
			r, err := media.NewReader[int32](t.Context(), rd.input(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			m := r.Metadata()
			if !slices.Equal(m.Artists(), []string{"Payload artist"}) || m.Album() != "Leading album" {
				t.Fatalf("artists %v, album %q", m.Artists(), m.Album())
			}
			if !slices.ContainsFunc(m.SourceTags(), func(f tag.SourceTag) bool {
				return f.Key == tag.Artists && slices.Contains(f.Values, "Leading artist")
			}) {
				t.Fatal("leading artist was lost from the source tags")
			}
			art := m.Artwork()
			if len(art) != 1 || art[0].Role != tag.ArtworkFront {
				t.Fatalf("artwork %v", art)
			}
			image, err := art[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = image.Close() }()
			if got, err := io.ReadAll(image); err != nil || !bytes.Equal(got, picture) {
				t.Fatalf("artwork %x, %v", got, err)
			}
			got := readAll(t, r)
			if !slices.Equal(got[0], pcm[0]) || !slices.Equal(got[1], pcm[1]) {
				t.Fatal("PCM differs from the written audio")
			}
		})
	}
}

func TestStackedTags(t *testing.T) {
	wav, pcm := waveFile(t, tag.Metadata{})
	for _, count := range []int{1, 2, 8} {
		var data []byte
		for i := range count {
			data = append(data, id3Text("TIT2", string(rune('a'+i)))...)
		}
		data = append(data, wav...)
		for _, rd := range readings {
			t.Run(rd.name, func(t *testing.T) {
				r, err := media.NewReader[int32](t.Context(), rd.input(data))
				if err != nil {
					t.Fatalf("%d tags: %v", count, err)
				}
				defer func() { _ = r.Close() }()
				titles := 0
				for _, f := range r.Metadata().SourceTags() {
					if f.Key == tag.Title {
						titles++
					}
				}
				if titles != count {
					t.Fatalf("%d titles, want %d", titles, count)
				}
				if got := readAll(t, r); !slices.Equal(got[0], pcm[0]) {
					t.Fatal("PCM differs")
				}
			})
		}
	}
}

func TestBrokenEnvelopes(t *testing.T) {
	wav, _ := waveFile(t, tag.Metadata{})
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"truncated header", []byte("ID3\x04"), io.ErrUnexpectedEOF},
		{"truncated tag", id3Text("TIT2", "title")[:12], io.ErrUnexpectedEOF},
		{"invalid header", []byte("ID3\xff\x00\x00\x00\x00\x00\x00"), media.ErrUnsupported},
		{"too many tags", append(bytes.Repeat(id3Text("TIT2", "title"), 9), wav...), media.ErrUnsupported},
		{"no audio", id3Text("TIT2", "title"), media.ErrUnsupported},
		{"second header invalid", append(id3Text("TIT2", "title"), "ID3\xff\x00\x00\x00\x00\x00\x00"...), media.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, rd := range readings {
				_, err := media.NewReader[int32](t.Context(), rd.input(tc.data))
				if !errors.Is(err, tc.want) {
					t.Errorf("%s: %v, want %v", rd.name, err, tc.want)
				}
			}
		})
	}
}

func TestDemuxerWrapsAndForwards(t *testing.T) {
	wav, pcm := waveFile(t, tag.Metadata{})
	tagBytes := id3Text("TIT2", "wrapped")
	data := append(slices.Clone(tagBytes), wav...)

	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	seeker, ok := r.(audio.FrameSeeker)
	if !ok {
		t.Fatal("a leading tag hid seeking")
	}
	counter, ok := r.(audio.FrameCounter)
	if n, known := counter.FrameCount(); !ok || !known || n != 5000 {
		t.Fatalf("frame count %d, known %v", n, known)
	}
	for _, at := range []int64{4000, 17, 0, 4999} {
		if err := seeker.SeekFrame(at); err != nil {
			t.Fatal(err)
		}
		buf := audio.Buffer[int32]{make([]int32, 8), make([]int32, 8)}
		n, _ := r.ReadFrames(buf)
		want := min(int64(8), 5000-at)
		if int64(n) != want || !slices.Equal(buf[0][:n], pcm[0][at:at+int64(n)]) {
			t.Fatalf("after seek to %d: %d frames %v", at, n, buf[0][:n])
		}
	}
}

func TestPacketOffsetsCountTheTag(t *testing.T) {
	wav, _ := waveFile(t, tag.Metadata{})
	tagBytes := id3Text("TIT2", "wrapped")
	data := append(slices.Clone(tagBytes), wav...)
	plain, err := (wave.Container{}).NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(wav), At: bytes.NewReader(wav), Size: int64(len(wav))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want, err := plain.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	var opener func(media.Input) (media.Demuxer, error)
	opts := media.DemuxOptions{Open: func(ctx context.Context, in media.Input) (media.Demuxer, error) { return opener(in) }}
	opener = func(in media.Input) (media.Demuxer, error) {
		return (wave.Container{}).NewDemuxer(t.Context(), in, opts)
	}
	d, err := (id3.Container{}).NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, opts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if got.Offset != want.Offset+int64(len(tagBytes)) {
		t.Fatalf("offset %d, want %d", got.Offset, want.Offset+int64(len(tagBytes)))
	}
}

func TestMetadataModes(t *testing.T) {
	wav, _ := waveFile(t, tag.Metadata{})
	picture := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	data := bytes.Join([][]byte{
		id3Text("TIT2", "Title"),
		id3Tag("APIC", append([]byte("\x03image/png\x00\x03cover\x00"), picture...)),
		wav,
	}, nil)
	var opts media.DemuxOptions
	opts.Open = func(_ context.Context, in media.Input) (media.Demuxer, error) {
		return (wave.Container{}).NewDemuxer(t.Context(), in, opts)
	}
	for _, tc := range []struct {
		mode    media.MetadataMode
		title   string
		artwork int
	}{
		{media.MetadataAll, "Title", 1},
		{media.MetadataTextOnly, "Title", 0},
		{media.MetadataNone, "", 0},
	} {
		opts.Metadata = tc.mode
		d, err := (id3.Container{}).NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, opts)
		if err != nil {
			t.Fatal(err)
		}
		m := d.(media.MetadataSource).Metadata()
		if m.Title() != tc.title || len(m.Artwork()) != tc.artwork {
			t.Errorf("mode %d: title %q, %d images", tc.mode, m.Title(), len(m.Artwork()))
		}
	}
}

func TestProbe(t *testing.T) {
	c := id3.Container{}
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"tag", id3Text("TIT2", "x"), true},
		{"short", []byte("ID3"), true},
		{"empty", nil, false},
		{"riff", []byte("RIFF....WAVE"), false},
		{"bad header", []byte("ID3\xff\x00\x00\x00\x00\x00\x00"), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
	if c.Extensions() != nil || c.Name() != "id3" {
		t.Fatal("unexpected name or extensions")
	}
}
