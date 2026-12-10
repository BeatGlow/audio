package caf_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/caf"
	"github.com/BeatGlow/audio/tag"
)

// chunkAt returns the offset of the header of the first chunk of a type.
func chunkAt(t testing.TB, file []byte, kind string) int {
	t.Helper()
	for pos := 8; pos+12 <= len(file); {
		size := int64(binary.BigEndian.Uint64(file[pos+4:]))
		if string(file[pos:pos+4]) == kind {
			return pos
		}
		if size < 0 {
			break
		}
		pos += 12 + int(size)
	}
	t.Fatalf("no %s chunk", kind)
	return 0
}

func decodeInt32(t testing.TB, file []byte) audio.Buffer[int32] {
	t.Helper()
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	return drainPlanes(t, r, 1000)
}

func TestUnknownDataSize(t *testing.T) {
	// A recorder leaves the data chunk at -1 while it writes. The audio is
	// whatever is there, down to the last whole frame.
	file := readFixture(t, "caf-s16le-stereo.caf")
	want := decodeInt32(t, file)
	patched := bytes.Clone(file)
	binary.BigEndian.PutUint64(patched[chunkAt(t, patched, "data")+4:], ^uint64(0))
	if got := decodeInt32(t, patched); !equal(got, want) {
		t.Errorf("size -1: %d frames, want %d", got.Frames(), want.Frames())
	}
	cut := patched[:len(patched)-3] // Not a whole frame.
	if got := decodeInt32(t, cut); got.Frames() != want.Frames()-1 {
		t.Errorf("cut mid-frame: %d frames, want %d", got.Frames(), want.Frames()-1)
	}
	info, err := media.Probe(t.Context(), bytes.NewReader(patched))
	if err != nil {
		t.Fatal(err)
	}
	if info.Streams[0].Frames != int64(want.Frames()) {
		t.Errorf("probed %d frames, want %d", info.Streams[0].Frames, want.Frames())
	}
}

func TestForwardOnlyInput(t *testing.T) {
	file := readFixture(t, "caf-s24be-51.caf")
	want := decodeInt32(t, file)
	for name, data := range map[string][]byte{"sized": file, "streamed": func() []byte {
		b := bytes.Clone(file)
		binary.BigEndian.PutUint64(b[chunkAt(t, b, "data")+4:], ^uint64(0))
		return b
	}()} {
		t.Run(name, func(t *testing.T) {
			r, err := media.NewReader[int32](t.Context(), forwardReader{bytes.NewReader(data)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if _, ok := r.(audio.FrameSeeker); ok {
				t.Error("a forward-only reader claims to seek")
			}
			if got := drainPlanes(t, r, 1000); !equal(got, want) {
				t.Errorf("%d frames, want %d", got.Frames(), want.Frames())
			}
		})
	}
	_, err := media.NewReader[int32](t.Context(), forwardReader{bytes.NewReader(readFixture(t, "caf-alac24-51-afconvert.caf"))})
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Errorf("ALAC from forward-only input: %v, want ErrSeekRequired", err)
	}
}

func TestPriming(t *testing.T) {
	// Priming frames come off the front, as PreSkip.
	file := bytes.Clone(readFixture(t, "caf-alac24-stereo-afconvert.caf"))
	want := decodeInt32(t, file)
	const priming = 100
	pakt := chunkAt(t, file, "pakt") + 12
	binary.BigEndian.PutUint32(file[pakt+16:], priming)
	binary.BigEndian.PutUint64(file[pakt+8:], uint64(want.Frames()-priming))
	info, err := media.Probe(t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if s := info.Streams[0]; s.PreSkip != priming || s.Frames != int64(want.Frames()-priming) {
		t.Fatalf("PreSkip %d Frames %d, want %d and %d", s.PreSkip, s.Frames, priming, want.Frames()-priming)
	}
	got := decodeInt32(t, file)
	if got.Frames() != want.Frames()-priming {
		t.Fatalf("%d frames, want %d", got.Frames(), want.Frames()-priming)
	}
	for ch := range got {
		for i := range got[ch] {
			if got[ch][i] != want[ch][i+priming] {
				t.Fatalf("channel %d frame %d differs", ch, i)
			}
		}
	}
}

func TestUnsupportedFormat(t *testing.T) {
	file := readFixture(t, "caf-aac-stereo-afconvert.caf")
	info, err := media.Probe(t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if s := info.Streams[0]; info.Container != "caf" || s.Codec != "" || s.NativeID != "aac " || s.Format.RateHz != 44100 {
		t.Errorf("stream %+v in %q", s, info.Container)
	}
	_, err = media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("open: %v, want ErrUnsupported", err)
	}
}

func TestNotCAF(t *testing.T) {
	file := readFixture(t, "caf-s16le-stereo.caf")
	for name, data := range map[string][]byte{
		"empty":     nil,
		"magic":     []byte("caff"),
		"version 2": append([]byte("caff\x00\x02\x00\x00"), file[8:]...),
		"no desc":   append(bytes.Clone(file[:8]), append([]byte("free"), file[12:]...)...),
		"wav":       []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00 padding padding padding padding"),
	} {
		ok, err := caf.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if ok || err != nil {
			t.Errorf("%s: Probe = %v, %v", name, ok, err)
		}
	}
	ok, err := caf.Container{}.Probe(t.Context(), bytes.NewReader(file), int64(len(file)))
	if !ok || err != nil {
		t.Errorf("Probe = %v, %v", ok, err)
	}
}

func TestTruncatedFilesDoNotPanic(t *testing.T) {
	for _, fx := range fixtures {
		file := readFixture(t, fx.file)
		for cut := 0; cut < len(file); cut += max(len(file)/41, 1) {
			r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file[:cut]))
			if err != nil {
				continue
			}
			for {
				_, err := r.NextBlock()
				if err != nil {
					break
				}
			}
			_ = r.Close()
		}
		// Flip bytes of the header chunks.
		for i := 0; i < min(len(file), 160); i++ {
			damaged := bytes.Clone(file)
			damaged[i] ^= 0xff
			r, err := media.NewReader[int32](t.Context(), bytes.NewReader(damaged))
			if err != nil {
				continue
			}
			for {
				if _, err := r.NextBlock(); err != nil {
					break
				}
			}
			_ = r.Close()
		}
	}
}

func TestPacketLimitAndCancel(t *testing.T) {
	file := readFixture(t, "caf-alac16-stereo-ffmpeg.caf")
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file), media.WithPacketLimit(2))
	if err != nil {
		t.Fatal(err)
	}
	var last error
	for last == nil {
		_, last = r.NextBlock()
	}
	if !errors.Is(last, media.ErrPacketLimit) {
		t.Errorf("limited read ended with %v", last)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r, err = media.NewReader[int32](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := r.NextBlock(); !errors.Is(err, context.Canceled) {
		t.Errorf("read after cancel: %v", err)
	}
}

func TestMetadataFromInfo(t *testing.T) {
	file := readFixture(t, "caf-alac24-stereo-afconvert.caf")
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	got := map[string]string{}
	for _, f := range r.Metadata().SourceTags() {
		got[f.Name] = f.Values[0]
	}
	if got["source bit depth"] != "I24" || got["approximate duration in seconds"] != "0.279" {
		t.Errorf("info tags %v", got)
	}
	d, err := caf.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(file), At: bytes.NewReader(file), Size: int64(len(file))},
		media.DemuxOptions{Metadata: media.MetadataNone})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if n := len(d.(media.MetadataSource).Metadata().SourceTags()); n != 0 {
		t.Errorf("%d tags with metadata off", n)
	}
}

func TestMetadataRoundTrip(t *testing.T) {
	fields := []tag.SourceTag{
		{Namespace: "caf", Name: "title", Values: []string{"Zeitgeber"}, Key: tag.Title},
		{Namespace: "caf", Name: "artist", Values: []string{"A", "B"}, Key: tag.Artists},
		{Namespace: "caf", Name: "album", Values: []string{"Uhr"}, Key: tag.Album},
		{Namespace: "caf", Name: "track number", Values: []string{"3"}, Key: tag.TrackNumber},
		{Namespace: "caf", Name: "track count", Values: []string{"12"}, Key: tag.TrackCount},
		{Namespace: "caf", Name: "genre", Values: []string{"Ambient"}, Key: tag.Genres},
		{Namespace: "caf", Name: "recorded date", Values: []string{"2026"}, Key: tag.Date},
		{Namespace: "caf", Name: "comments", Values: []string{"naïve café"}},
	}
	meta := tag.NewMetadata(fields, nil)
	c := muxCases[1]
	for name, w := range map[string]io.Writer{"seekable": &memFile{}, "forward": &forwardWriter{}} {
		t.Run(name, func(t *testing.T) {
			writeCase(t, c, w, media.WithMetadata(meta))
			var file []byte
			switch v := w.(type) {
			case *memFile:
				file = v.buf
			case *forwardWriter:
				file = v.buf.Bytes()
			}
			r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			m := r.Metadata()
			if m.Title() != "Zeitgeber" || m.Album() != "Uhr" || m.TrackNumber() != 3 || m.TrackCount() != 12 ||
				m.Date() != "2026" || len(m.Genres()) != 1 || m.Genres()[0] != "Ambient" {
				t.Errorf("metadata %+v", m.SourceTags())
			}
			if a := m.Artists(); len(a) != 1 || a[0] != "A; B" {
				t.Errorf("artists %q", a)
			}
			var comment string
			for _, f := range m.SourceTags() {
				if f.Name == "comments" {
					comment = f.Values[0]
				}
			}
			if comment != "naïve café" {
				t.Errorf("comments %q", comment)
			}
		})
	}
}

func TestStrictRejectsArtwork(t *testing.T) {
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "", 1, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader([]byte{0})), nil
	})
	var f memFile
	c := muxCases[1]
	err := writeAll(t.Context(), &f, c.codec, c.format(), signal[int32](c.format(), 10),
		media.WithMetadata(tag.NewMetadata(nil, []tag.Artwork{art})), media.WithStrictMetadata())
	if !errors.Is(err, media.ErrUnsupportedOption) {
		t.Errorf("strict artwork: %v", err)
	}
}
