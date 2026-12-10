package ogg_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

func titled(title string) media.WriterOption {
	return media.WithMetadata(tag.NewMetadata([]tag.SourceTag{{
		Namespace: "vorbis", Name: "TITLE", Values: []string{title}, Key: tag.Title,
	}}, nil))
}

// link is one file of a chain and its frames.
type linkFile struct {
	file   []byte
	frames int
	title  string
}

// makeLinks writes one file per frame count, each with its own title and
// its own signal, so a chain of them has links that differ.
func makeLinks[T audio.Sample](t *testing.T, id media.CodecID, f audio.Format, signal func(ch, frames, seed int) audio.Buffer[T], counts []int) []linkFile {
	var links []linkFile
	for i, n := range counts {
		var b bytes.Buffer
		title := fmt.Sprintf("link %d", i)
		if err := newWrite(t.Context(), &b, id, f, signal(len(f.Layout), n, i), 3000, titled(title)); err != nil {
			t.Fatal(err)
		}
		links = append(links, linkFile{b.Bytes(), n, title})
	}
	return links
}

func chain(links []linkFile) []byte {
	var out []byte
	for _, l := range links {
		out = append(out, l.file...)
	}
	return out
}

func shifted(seed int, in audio.Buffer[float32]) audio.Buffer[float32] {
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] *= 1 / float32(seed+1)
		}
	}
	return in
}

func TestChained(t *testing.T) {
	counts := []int{9000, 4321, 12000}
	t.Run("opus", func(t *testing.T) {
		links := makeLinks(t, ogg.CodecOpus, floatFormat(48000, 2),
			func(ch, n, seed int) audio.Buffer[float32] { return shifted(seed, floatSignal(ch, n)) }, counts)
		checkChain[float32](t, links)
	})
	t.Run("vorbis", func(t *testing.T) {
		links := makeLinks(t, ogg.CodecVorbis, floatFormat(44100, 2),
			func(ch, n, seed int) audio.Buffer[float32] { return shifted(seed, floatSignal(ch, n)) }, counts)
		checkChain[int32](t, links)
	})
	t.Run("flac", func(t *testing.T) {
		f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
		links := makeLinks(t, ogg.CodecFLAC, f,
			func(ch, n, seed int) audio.Buffer[int32] {
				in := intSignal(ch, n, 16)
				for c := range in {
					for i := range in[c] {
						in[c][i] >>= seed
					}
				}
				return in
			}, counts)
		checkChain[int32](t, links)
	})
}

func checkChain[T audio.Sample](t *testing.T, links []linkFile) {
	ctx := t.Context()
	file := chain(links)

	// What each link decodes alone.
	var each []audio.Buffer[T]
	for _, l := range links {
		r, err := media.NewReader[T](ctx, bytes.NewReader(l.file))
		if err != nil {
			t.Fatal(err)
		}
		each = append(each, drain[T](t, r, 777))
		_ = r.Close()
		if each[len(each)-1].Frames() != l.frames {
			t.Fatalf("link decodes %d frames, wrote %d", each[len(each)-1].Frames(), l.frames)
		}
	}

	// The reader plays every link, and does so without random access too.
	for name, in := range map[string]io.Reader{"random": bytes.NewReader(file), "forward": forwardOnly(file)} {
		r, err := media.NewReader[T](ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		got := drain[T](t, r, 1500)
		var total int
		for _, e := range each {
			total += e.Frames()
		}
		if got.Frames() != total {
			t.Fatalf("%s: %d frames, want %d", name, got.Frames(), total)
		}
		at := 0
		for i, e := range each {
			if !equalBuffers(slice(got, at, at+e.Frames()), e) {
				t.Errorf("%s: link %d differs", name, i)
			}
			at += e.Frames()
		}
		if name == "random" {
			checkChainTitles(t, r, links)
		}
		_ = r.Close()
	}

	// An explicit choice of stream stays on that link.
	r, err := media.NewReader[T](ctx, bytes.NewReader(file), media.WithStream(0))
	if err != nil {
		t.Fatal(err)
	}
	if got := drain[T](t, r, 4000); !equalBuffers(got, each[0]) {
		t.Errorf("WithStream(0) read %d frames, want the first link's %d", got.Frames(), each[0].Frames())
	}
	_ = r.Close()

	// Streams grows as the demuxer reaches each link, and every link seeks
	// and counts, also after a later link opened.
	d, err := ogg.Container{}.NewDemuxer(ctx, media.Input{Reader: bytes.NewReader(file), At: bytes.NewReader(file), Size: int64(len(file))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Streams()); n != 1 {
		t.Fatalf("%d streams at open, want 1", n)
	}
	var perStream [3]int
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Stream >= len(d.Streams()) {
			t.Fatalf("packet of stream %d before it is listed", p.Stream)
		}
		if perStream[p.Stream] == 0 {
			if p.PTS != 0 && p.Stream == 0 {
				t.Errorf("first PTS = %d", p.PTS)
			}
		}
		perStream[p.Stream]++
	}
	if n := len(d.Streams()); n != len(links) {
		t.Fatalf("%d streams, want %d", n, len(links))
	}
	counter := d.(media.StreamLengther)
	seeker := d.(media.PacketSeeker)
	for i, l := range links {
		s := d.Streams()[i]
		n, ok := counter.StreamLength(i)
		if s.Frames != media.NoTime {
			n, ok = s.Frames, true
		}
		if !ok || int(n) != l.frames {
			t.Errorf("link %d: %d frames (%v), want %d", i, n, ok, l.frames)
		}
	}
	// Seek back into the first link; reading continues through the links
	// that are already known, without adding streams.
	landed, err := seeker.SeekPacket(0, 5000+d.Streams()[0].PreSkip)
	if err != nil || landed < 0 {
		t.Fatalf("seek in link 0: %d, %v", landed, err)
	}
	var again [3]int
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		again[p.Stream]++
	}
	if len(d.Streams()) != len(links) || again[1] != perStream[1] || again[2] != perStream[2] || again[0] == 0 || again[0] > perStream[0] {
		t.Errorf("after the seek: %d streams, %v packets, first read %v", len(d.Streams()), again, perStream)
	}
	_ = d.Close()
}

// checkChainTitles reads a chained file through to its end and checks that
// each link announced its own tags where it starts.
func checkChainTitles[T audio.Sample](t *testing.T, r media.Reader[T], links []linkFile) {
	t.Helper()
	// The reader has already been drained, so the updates queued during the
	// read are waiting.
	updates := r.TakeMetadataUpdates()
	var got []string
	var frames []int64
	for _, u := range updates {
		got = append(got, u.Metadata.Title())
		frames = append(frames, u.Frame)
	}
	var want []string
	at, wantFrames := int64(0), []int64{}
	for i, l := range links {
		if i > 0 {
			want = append(want, l.title)
			wantFrames = append(wantFrames, at)
		}
		at += int64(l.frames)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) || fmt.Sprint(frames) != fmt.Sprint(wantFrames) {
		t.Errorf("metadata updates %v at %v, want %v at %v", got, frames, want, wantFrames)
	}
	if r.Metadata().Title() != links[len(links)-1].title {
		t.Errorf("final title %q", r.Metadata().Title())
	}
}

// TestSeekLongFiles seeks in files with many pages, against their full
// decode, for every codec.
func TestSeekLongFiles(t *testing.T) {
	const frames = 200000
	t.Run("opus", func(t *testing.T) {
		var b bytes.Buffer
		if err := newWrite(t.Context(), &b, ogg.CodecOpus, floatFormat(48000, 2), floatSignal(2, frames), 5000); err != nil {
			t.Fatal(err)
		}
		checkLongSeeks[float32](t, b.Bytes(), frames)
	})
	t.Run("vorbis", func(t *testing.T) {
		var b bytes.Buffer
		if err := newWrite(t.Context(), &b, ogg.CodecVorbis, floatFormat(44100, 2), floatSignal(2, frames), 5000); err != nil {
			t.Fatal(err)
		}
		checkLongSeeks[int32](t, b.Bytes(), frames)
	})
	t.Run("flac", func(t *testing.T) {
		var b bytes.Buffer
		f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
		if err := newWrite(t.Context(), &b, ogg.CodecFLAC, f, intSignal(2, frames, 16), 5000); err != nil {
			t.Fatal(err)
		}
		checkLongSeeks[int32](t, b.Bytes(), frames)
	})
}

func checkLongSeeks[T audio.Sample](t *testing.T, file []byte, frames int) {
	r, err := media.NewReader[T](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	full := drain[T](t, r, 4096)
	if full.Frames() != frames {
		t.Fatalf("%d frames, want %d", full.Frames(), frames)
	}
	seeker := r.(audio.FrameSeeker)
	seeks := 0
	state := uint64(12345)
	for range 150 {
		state = state*6364136223846793005 + 1442695040888963407
		at := int64(state>>33) % int64(frames+1)
		if err := seeker.SeekFrame(at); err != nil {
			t.Fatalf("seek %d: %v", at, err)
		}
		got, err := readSome(r, 1+int(at%3000))
		if err != nil && err != io.EOF {
			t.Fatalf("read after seek %d: %v", at, err)
		}
		// Noise needs more than 1e-3 to converge from the pre-roll.
		if !closeWithin(got, slice(full, int(at), int(at)+got.Frames()), 0.1) {
			t.Fatalf("seek %d: PCM differs from the full decode", at)
		}
		if want := min(1+int(at%3000), frames-int(at)); got.Frames() != want {
			t.Fatalf("seek %d: %d frames, want %d", at, got.Frames(), want)
		}
		seeks++
	}
	t.Logf("%d random seeks in %d frames, %d bytes", seeks, frames, len(file))
}

// TestTruncated reads truncated copies of the fixtures.
func TestTruncated(t *testing.T) {
	for _, name := range []string{"flac-stereo-24.oga", "opus-stereo.opus", "vorbis-stereo.ogg", "vorbis-51.ogg"} {
		file := readFixture(t, name)
		for _, cut := range []int{0, 1, 4, 16, 27, 64, 300, len(file) / 4, len(file) / 2, len(file) * 9 / 10, len(file) - 1} {
			t.Run(fmt.Sprintf("%s/%d", name, cut), func(t *testing.T) {
				data := file[:cut]
				if name == "opus-stereo.opus" {
					checkDamaged[float32](t, data)
				} else {
					checkDamaged[int32](t, data)
				}
			})
		}
	}
}

func checkDamaged[T audio.Sample](t *testing.T, data []byte) {
	cur, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
	if err != nil {
		return // A file cut inside its headers does not open.
	}
	defer func() { _ = cur.Close() }()
	if _, rerr := drainErr(cur, 999); rerr != nil && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		t.Errorf("read error %v", rerr)
	}
}

func TestOptionsAndErrors(t *testing.T) {
	file := readFixture(t, "opus-stereo.opus")
	if _, err := media.NewReader[float32](t.Context(), bytes.NewReader(file), media.WithTrack(1)); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
	r, err := media.NewReader[float32](t.Context(), bytes.NewReader(file), media.WithPacketLimit(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drainErr(r, 500); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("packet limit: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := media.NewReader[float32](ctx, bytes.NewReader(file)); err == nil {
		t.Error("canceled context opened")
	}
	for _, mode := range []media.MetadataMode{media.MetadataAll, media.MetadataTextOnly, media.MetadataNone} {
		d, err := ogg.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(file), Size: -1}, media.DemuxOptions{Metadata: mode})
		if err != nil {
			t.Fatal(err)
		}
		n := len(d.(media.MetadataSource).Metadata().SourceTags())
		if (mode == media.MetadataNone) != (n == 0) {
			t.Errorf("mode %d: %d tags", mode, n)
		}
	}
	for _, probe := range []struct {
		data []byte
		want bool
	}{
		{nil, false}, {[]byte("Ogx"), false}, {[]byte("O"), true}, {[]byte("OggS"), true}, {file, true},
		{append([]byte("OggS\x01"), make([]byte, 40)...), false},
		{[]byte("RIFFxxxxWAVE"), false},
	} {
		got, err := ogg.Container{}.Probe(t.Context(), bytes.NewReader(probe.data), int64(len(probe.data)))
		if err != nil || got != probe.want {
			t.Errorf("probe %q = %v, %v", probe.data[:min(8, len(probe.data))], got, err)
		}
	}
}

func TestArtwork(t *testing.T) {
	cover := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "cover", int64(len(cover)),
		func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(cover)), nil })
	md := tag.NewMetadata([]tag.SourceTag{{Namespace: "vorbis", Name: "TITLE", Values: []string{"T"}, Key: tag.Title}}, []tag.Artwork{art})
	for _, id := range []media.CodecID{ogg.CodecOpus, ogg.CodecVorbis, ogg.CodecFLAC} {
		t.Run(string(id), func(t *testing.T) {
			var b bytes.Buffer
			var err error
			if id == ogg.CodecFLAC {
				f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
				err = newWrite(t.Context(), &b, id, f, intSignal(2, 2000, 16), 1000, media.WithMetadata(md))
			} else {
				err = newWrite(t.Context(), &b, id, floatFormat(48000, 2), floatSignal(2, 2000), 1000, media.WithMetadata(md))
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"all", "forward"} {
				var in io.Reader = bytes.NewReader(b.Bytes())
				if mode == "forward" {
					in = forwardOnly(b.Bytes())
				}
				info, err := media.Probe(t.Context(), in)
				if err != nil {
					t.Fatal(err)
				}
				pics := info.Metadata.Artwork()
				if len(pics) != 1 || pics[0].MIMEType != "image/png" || pics[0].Role != tag.ArtworkFront {
					t.Fatalf("%s: pictures %+v", mode, pics)
				}
				rc, err := pics[0].Open(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				data, _ := io.ReadAll(rc)
				if !bytes.Equal(data, cover) {
					t.Errorf("%s: picture data differs", mode)
				}
			}
		})
	}
}
