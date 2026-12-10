package aiff_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aiff"
	"github.com/BeatGlow/audio/tag"
)

// encCase is one container and codec with one input format.
type encCase struct {
	profile   string // A label for the profile.
	container media.MuxContainer
	codec     media.CodecID
	format    audio.Format
}

func (c encCase) String() string {
	return fmt.Sprintf("%s/%s/%dch-%v%d", c.profile, c.codec, len(c.format.Layout), c.format.Encoding.Kind, c.format.Encoding.Bits)
}

var (
	surround51 = audio.LayoutFromMask(6, 0x3f)
	discrete   = audio.Layout{"channel-1", "channel-3", "channel-2"}
	layouts    = []audio.Layout{audio.MonoLayout, audio.StereoLayout, audio.LayoutFromMask(6, 0), surround51, discrete}
)

func pcmID(bits int) media.CodecID {
	if bits <= 8 {
		return "pcm-s8"
	}
	return media.CodecID(fmt.Sprintf("pcm-s%dbe", (bits+7)/8*8))
}

func signedFormat(rate int, layout audio.Layout, bits int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}}
}

func floatFormat(rate int, layout audio.Layout, bits int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: bits}}
}

// encodeCases covers every AIFF and AIFF-C profile.
func encodeCases() []encCase {
	var cases []encCase
	for _, layout := range layouts {
		for _, bits := range []int{8, 12, 16, 20, 24, 32} {
			if len(layout) > 3 && bits != 16 && bits != 24 {
				continue
			}
			f := signedFormat(44100, layout, bits)
			cases = append(cases,
				encCase{"aiff", aiff.Container{}, pcmID(bits), f},
				encCase{"aifc", aiff.AIFC, pcmID(bits), f})
		}
		cases = append(cases,
			encCase{"aifc", aiff.AIFC, "pcm-f32be", floatFormat(48000, layout, 32)},
			encCase{"aifc", aiff.AIFC, "pcm-f64be", floatFormat(96000, layout, 64)},
			encCase{"aifc-float32", aiff.AIFC, "pcm-f32be", floatFormat(48000, layout, 32)},
			encCase{"aifc-float64", aiff.AIFC, "pcm-f64be", floatFormat(96000, layout, 64)},
			encCase{"aifc-twos", aiff.AIFCTwos, "pcm-s16be", signedFormat(44100, layout, 16)},
			encCase{"aifc-sowt", aiff.AIFC, "pcm-s16le", signedFormat(44100, layout, 16)},
			encCase{"aifc-alaw", aiff.AIFC, "alaw", signedFormat(8000, layout, 16)},
			encCase{"aifc-mulaw", aiff.AIFC, "mulaw", signedFormat(8000, layout, 16)},
			encCase{"aifc-ima4", aiff.AIFC, "ima4", signedFormat(22050, layout, 16)},
		)
	}
	return cases
}

// decodeChecks counts the files read back by checkDecode.
var decodeChecks atomic.Int64

var frameCounts = []int{0, 1, 63, 64, 65, 1000, 20000}

// testMetadata has text and artwork for the ID3 chunk.
func testMetadata() tag.Metadata {
	cover := []byte("\x89PNG not really an image")
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "Cover", int64(len(cover)),
		func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(cover)), nil })
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"One", "Two"}},
	}, []tag.Artwork{art})
}

func TestWriteReadsBack(t *testing.T) {
	cases := encodeCases()
	files := 0
	for _, c := range cases {
		t.Run(c.String(), func(t *testing.T) {
			switch {
			case c.format.Encoding.Kind == audio.FloatPCM && c.format.Encoding.Bits == 64:
				checkWrite[float64](t, c, &files)
			case c.format.Encoding.Kind == audio.FloatPCM:
				checkWrite[float32](t, c, &files)
			default:
				checkWrite[int32](t, c, &files)
			}
		})
	}
	t.Logf("wrote %d files and read back %d", files, decodeChecks.Load())
}

func checkWrite[T audio.Sample](t *testing.T, c encCase, files *int) {
	ctx := t.Context()
	counts := frameCounts
	if len(c.format.Layout) > 3 {
		counts = []int{0, 65, 20000}
	}
	for _, frames := range counts {
		in := signal[T](c.format, frames)
		modes := []struct {
			name   string
			known  bool
			origin int
			meta   bool
		}{
			{"known", true, 0, false},
			{"patched", false, 0, false},
			{"patched-origin", false, 5, false},
			{"known-meta", true, 0, true},
			{"patched-meta", false, 0, true},
		}
		for _, m := range modes {
			var opts []media.WriterOption
			if m.known {
				opts = append(opts, media.WithFrameCount(int64(frames)))
			}
			if m.meta {
				opts = append(opts, media.WithMetadata(testMetadata()))
			}
			w := &memFile{buf: bytes.Repeat([]byte{0xee}, m.origin)}
			w.pos = int64(m.origin)
			if err := newEncode(ctx, w, c.container, c.codec, c.format, in, opts...); err != nil {
				// The profile refuses this input, as for sizes the format cannot hold.
				continue
			}
			*files++
			checkDecode[T](t, c, w.buf[m.origin:], in, frames, m.meta)
		}
	}
}

// lossless reports whether the codec stores the samples exactly.
func lossless(c encCase) bool {
	switch c.codec {
	case "alaw", "mulaw", "ima4":
		return false
	}
	return true
}

// checkDecode reads a written file back and checks the format, length,
// metadata, probe result, PCM and seeking against what was written.
func checkDecode[T audio.Sample](t *testing.T, c encCase, file []byte, in audio.Buffer[T], frames int, meta bool) {
	t.Helper()
	decodeChecks.Add(1)
	ctx := t.Context()
	cur, err := media.NewReader[T](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	t.Cleanup(func() { _ = cur.Close() })
	nc, ok := any(cur).(audio.FrameCounter)
	if !ok {
		t.Fatal("new reader has no frame count")
	}
	nf, _ := nc.FrameCount()
	if c.codec != "ima4" && int(nf) != frames {
		t.Fatalf("frame count = %d, wrote %d", nf, frames)
	}
	if meta && len(cur.Metadata().Artwork()) != 1 {
		t.Fatal("artwork lost")
	}

	// Probe reports the codec and length without decoding.
	info, err := media.Probe(ctx, bytes.NewReader(file))
	if err != nil || info.Container != aiff.Name || len(info.Streams) != 1 ||
		info.Streams[0].Codec != c.codec || info.Streams[0].Frames != nf ||
		info.Streams[0].TimeBase != c.format.RateHz || !slices.Equal(info.Streams[0].Format.Layout, c.format.Layout) {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	sameMetadata(t, info.Metadata, cur.Metadata())

	// A full read, in chunks that do not divide the packets.
	full := drain[T](t, cur, 1237)
	if int64(full.Frames()) != nf {
		t.Fatalf("read %d frames, the file has %d", full.Frames(), nf)
	}
	if lossless(c) && cur.PCMFormat().Equal(c.format) && !equalBuffers(full, in) {
		t.Fatal("decoded PCM differs from the input")
	}

	// Seek and read, in an order that goes backward and forward. The samples
	// after a seek are the ones of the full read.
	targets := []int64{0, 1, 63, 64, 65, 127, 128, nf / 2, nf - 1, nf, 3, nf}
	for _, chunk := range []int{1, 100} {
		for _, at := range targets {
			if at < 0 || at > nf {
				continue
			}
			if err := cur.(audio.FrameSeeker).SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			n := chunk + int(at%7)
			got, rerr := readSome(cur, n)
			end := min(at+int64(n), nf)
			want := make(audio.Buffer[T], len(full))
			for ch := range want {
				want[ch] = full[ch][at:end]
			}
			if !equalBuffers(got, want) || rerr != nil && !errors.Is(rerr, io.EOF) {
				t.Fatalf("seek %d then read: %v, %d frames, want %d", at, rerr, got.Frames(), end-at)
			}
		}
	}
	if err := cur.(audio.FrameSeeker).SeekFrame(nf + 1); err == nil {
		t.Fatal("seek past the end succeeded")
	}
}

func TestForwardOnlyInputNeedsRandomAccess(t *testing.T) {
	c := encodeCases()[2]
	in := signal[int32](c.format, 100)
	var file bytes.Buffer
	if err := newEncode(t.Context(), &file, c.container, c.codec, c.format, in, media.WithFrameCount(100)); err != nil {
		t.Fatal(err)
	}
	_, err := media.NewReader[int32](t.Context(), iotest.OneByteReader(bytes.NewReader(file.Bytes())))
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("forward-only: %v, want a seek error", err)
	}
}

func TestWriterNeedsSeekWithoutFrameCount(t *testing.T) {
	c := encodeCases()[2]
	in := signal[int32](c.format, 10)
	var plain bytes.Buffer
	err := newEncode(t.Context(), &plain, aiff.Container{}, c.codec, c.format, in)
	if !errors.Is(err, media.ErrSeekRequired) || plain.Len() != 0 {
		t.Fatalf("got %v, %d bytes written", err, plain.Len())
	}
}

func TestWriteRejectsUnsupportedInput(t *testing.T) {
	type bad struct {
		name      string
		profile   string
		container media.MuxContainer
		codec     media.CodecID
		format    audio.Format
	}
	for _, b := range []bad{
		{"twos 24-bit", "aifc-twos", aiff.AIFCTwos, "pcm-s24be", signedFormat(44100, audio.StereoLayout, 24)},
		{"twos 12-bit", "aifc-twos", aiff.AIFCTwos, "pcm-s16be", signedFormat(44100, audio.StereoLayout, 12)},
		{"sowt 12-bit", "aifc-sowt", aiff.AIFC, "pcm-s16le", signedFormat(44100, audio.StereoLayout, 12)},
		{"alaw 24-bit", "aifc-alaw", aiff.AIFC, "alaw", signedFormat(8000, audio.StereoLayout, 24)},
		{"ima4 12-bit", "aifc-ima4", aiff.AIFC, "ima4", signedFormat(8000, audio.StereoLayout, 12)},
		{"unmappable channel", "aiff", aiff.Container{}, "pcm-s16be", signedFormat(44100, audio.Layout{audio.FrontLeft, "lfe-ish"}, 16)},
		{"rate too high", "aiff", aiff.Container{}, "pcm-s16be", signedFormat(2_000_000, audio.StereoLayout, 16)},
	} {
		t.Run(b.name, func(t *testing.T) {
			in := signal[int32](b.format, 10)
			if err := newEncode(t.Context(), &memFile{}, b.container, b.codec, b.format, in, media.WithFrameCount(10)); err == nil {
				t.Fatal("the writer accepted the input")
			}
		})
	}
	t.Run("float in AIFF", func(t *testing.T) {
		f := floatFormat(44100, audio.StereoLayout, 32)
		in := signal[float32](f, 4)
		nerr := newEncode(t.Context(), &memFile{}, aiff.Container{}, "pcm-f32be", f, in, media.WithFrameCount(4))
		if !errors.Is(nerr, media.ErrUnsupported) {
			t.Fatalf("got %v", nerr)
		}
	})
	t.Run("declared count too large", func(t *testing.T) {
		f := signedFormat(44100, audio.StereoLayout, 16)
		nerr := newEncode(t.Context(), &memFile{}, aiff.Container{}, "pcm-s16be", f, signal[int32](f, 1), media.WithFrameCount(1<<31))
		if !errors.Is(nerr, media.ErrFrameCount) {
			t.Fatalf("got %v", nerr)
		}
	})
	t.Run("short of declared count", func(t *testing.T) {
		f := signedFormat(44100, audio.StereoLayout, 16)
		nerr := newEncode(t.Context(), &memFile{}, aiff.Container{}, "pcm-s16be", f, signal[int32](f, 5), media.WithFrameCount(10))
		if !errors.Is(nerr, media.ErrFrameCount) {
			t.Fatalf("new %v", nerr)
		}
	})
}

// TestHandcraftedFile reads a file in which the sound data starts after an
// offset field, text chunks of odd size come first and COMM follows them.
func TestHandcraftedFile(t *testing.T) {
	f := signedFormat(32000, audio.StereoLayout, 16)
	in := signal[int32](f, 300)
	var base bytes.Buffer
	if err := newEncode(t.Context(), &base, aiff.Container{}, "pcm-s16be", f, in, media.WithFrameCount(300)); err != nil {
		t.Fatal(err)
	}
	src := base.Bytes()
	ssnd, n := chunk(t, src, "SSND")
	samples := src[ssnd+16 : ssnd+8+n]

	var file bytes.Buffer
	file.WriteString("FORM\x00\x00\x00\x00AIFF")
	file.WriteString("NAME\x00\x00\x00\x03abc\x00")
	file.WriteString("ANNO\x00\x00\x00\x04note")
	comm, cn := chunk(t, src, "COMM")
	file.Write(src[comm : comm+8+cn])
	file.WriteString("SSND")
	file.Write([]byte{0, 0, 0, byte(8 + 6 + len(samples)), 0, 0, 0, 6, 0, 0, 0, 0})
	file.Write([]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff})
	file.Write(samples)
	out := file.Bytes()
	out[4], out[5], out[6], out[7] = 0, 0, byte((len(out)-8)>>8), byte(len(out)-8)
	ssndAt, _ := chunk(t, out, "SSND")
	size := 8 + 6 + len(samples)
	out[ssndAt+4], out[ssndAt+5], out[ssndAt+6], out[ssndAt+7] = 0, 0, byte(size>>8), byte(size)

	checkDecode[int32](t, encCase{"aiff", aiff.Container{}, "pcm-s16be", f}, out, in, 300, false)
	cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cur.Close() })
	if got := cur.Metadata().Title(); got != "abc" {
		t.Errorf("title = %q", got)
	}
	if !equalBuffers(drain[int32](t, cur, 100), in) {
		t.Error("samples differ from the source")
	}
}

func TestTruncatedFilesAreRefusedOrReadShort(t *testing.T) {
	for _, c := range []encCase{encodeCases()[2], {"aifc-ima4", aiff.AIFC, "ima4", signedFormat(8000, audio.StereoLayout, 16)}} {
		var file bytes.Buffer
		in := signal[int32](c.format, 500)
		if err := newEncode(t.Context(), &file, c.container, c.codec, c.format, in, media.WithFrameCount(500), media.WithMetadata(testMetadata())); err != nil {
			t.Fatal(err)
		}
		b := file.Bytes()
		for _, cut := range []int{0, 5, 12, 20, 40, 60, len(b) / 2, len(b) - 20, len(b) - 1} {
			cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(b[:cut]))
			if cur != nil {
				_ = cur.Close()
			}
			if cut < 20 && err == nil {
				t.Errorf("%s cut at %d: opened", c, cut)
			}
		}
	}
}

func TestUnsupportedCompressionIsProbedButNotDecoded(t *testing.T) {
	f := signedFormat(8000, audio.MonoLayout, 16)
	var file bytes.Buffer
	if err := newEncode(t.Context(), &file, aiff.AIFC, "ima4", f, signal[int32](f, 64), media.WithFrameCount(64)); err != nil {
		t.Fatal(err)
	}
	b := file.Bytes()
	at, _ := chunk(t, b, "COMM")
	copy(b[at+8+18:], "MAC3")
	info, err := media.Probe(t.Context(), bytes.NewReader(b))
	if err != nil || info.Container != aiff.Name || info.Streams[0].Codec != "" || info.Streams[0].NativeID != "MAC3" {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(b)); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("new reader error = %v", err)
	}
}

func TestProbeRejectsOtherInput(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":   nil,
		"riff":    []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00"),
		"no comm": []byte("FORM\x00\x00\x00\x04AIFF"),
	} {
		ok, err := aiff.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if ok || err != nil {
			t.Errorf("%s: probe = %v, %v", name, ok, err)
		}
	}
}

func TestProbeReportsCutShortHeader(t *testing.T) {
	data := []byte("FORM")
	ok, err := aiff.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
	if ok || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("probe = %v, %v; want false and an unexpected EOF", ok, err)
	}
}

func TestReadHonorsOptions(t *testing.T) {
	f := signedFormat(8000, audio.StereoLayout, 16)
	var file bytes.Buffer
	if err := newEncode(t.Context(), &file, aiff.Container{}, "pcm-s16be", f, signal[int32](f, 100000), media.WithFrameCount(100000), media.WithMetadata(testMetadata())); err != nil {
		t.Fatal(err)
	}
	t.Run("packet limit", func(t *testing.T) {
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file.Bytes()), media.WithPacketLimit(2))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		for {
			if _, err = r.NextBlock(); err != nil {
				break
			}
		}
		if !errors.Is(err, media.ErrPacketLimit) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		r, err := media.NewReader[int32](ctx, bytes.NewReader(file.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		cancel()
		if _, err := r.NextBlock(); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("track", func(t *testing.T) {
		_, err := media.NewReader[int32](t.Context(), bytes.NewReader(file.Bytes()), media.WithTrack(1))
		if !errors.Is(err, media.ErrTrackSelectionUnsupported) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("sample rate", func(t *testing.T) {
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file.Bytes()), media.WithRateHz(16000))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		if r.PCMFormat().RateHz != 16000 {
			t.Fatalf("rate = %d", r.PCMFormat().RateHz)
		}
	})
	t.Run("metadata modes", func(t *testing.T) {
		in := media.Input{Reader: bytes.NewReader(file.Bytes()), At: bytes.NewReader(file.Bytes()), Size: int64(file.Len())}
		for mode, wantArt := range map[media.MetadataMode]int{media.MetadataAll: 1, media.MetadataTextOnly: 0, media.MetadataNone: 0} {
			d, err := aiff.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{Metadata: mode})
			if err != nil {
				t.Fatal(err)
			}
			m := d.(media.MetadataSource).Metadata()
			wantTitle := "A title"
			if mode == media.MetadataNone {
				wantTitle = ""
			}
			if m.Title() != wantTitle || len(m.Artwork()) != wantArt {
				t.Errorf("mode %d: title %q, %d pictures", mode, m.Title(), len(m.Artwork()))
			}
		}
	})
}

func TestSeekLandsOnIMA4Groups(t *testing.T) {
	f := signedFormat(8000, audio.StereoLayout, 16)
	var file bytes.Buffer
	if err := newEncode(t.Context(), &file, aiff.AIFC, "ima4", f, signal[int32](f, 1000), media.WithFrameCount(1000)); err != nil {
		t.Fatal(err)
	}
	in := media.Input{Reader: bytes.NewReader(file.Bytes()), At: bytes.NewReader(file.Bytes()), Size: int64(file.Len())}
	d, err := aiff.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seeker := d.(media.PacketSeeker)
	for _, c := range []struct{ pts, land int64 }{{0, 0}, {63, 0}, {64, 64}, {200, 192}, {1000, 960}, {5000, 1024}} {
		got, err := seeker.SeekPacket(0, c.pts)
		if err != nil || got != c.land {
			t.Errorf("seek %d landed %d, %v; want %d", c.pts, got, err, c.land)
		}
		if c.pts < 1000 {
			p, err := d.ReadPacket()
			if err != nil || p.PTS != c.land || p.Duration%64 != 0 || !p.Sync {
				t.Errorf("packet after seek %d = %+v, %v", c.pts, p, err)
			}
		}
	}
	if _, err := d.ReadPacket(); err != nil {
		// The last seek went to the end, so this must be EOF.
		if err != io.EOF {
			t.Errorf("read at end: %v", err)
		}
	}
}

func TestRegistration(t *testing.T) {
	names := map[string]bool{}
	for _, c := range media.Containers() {
		names[c.Name()] = true
	}
	for _, n := range []string{aiff.Name, aiff.NameAIFC, aiff.NameAIFCTwos} {
		if !names[n] {
			t.Errorf("container %q not registered", n)
		}
	}
	var want = map[string][]media.CodecID{
		"aiff":      {"pcm-s8", "pcm-s16be", "pcm-s24be", "pcm-s32be", "pcm-s16le", "pcm-s24le", "pcm-s32le", "pcm-f32be", "pcm-f64be", "alaw", "mulaw", "ima4"},
		"aifc":      {"pcm-s8", "pcm-s16be", "pcm-s24be", "pcm-s32be", "pcm-s16le", "pcm-f32be", "pcm-f64be", "alaw", "mulaw", "ima4"},
		"aifc-twos": {"pcm-s16be"},
	}
	for name, ids := range want {
		var got []media.CodecID
		for _, m := range media.Mappings(name) {
			got = append(got, m.Codec())
		}
		slices.Sort(got)
		slices.Sort(ids)
		if !slices.Equal(got, ids) {
			t.Errorf("%s mappings = %v, want %v", name, got, ids)
		}
	}
	for _, c := range []interface{ Accepts(media.CodecID) bool }{aiff.Container{}, aiff.AIFC, aiff.AIFCTwos} {
		if c.Accepts("flac") || c.Accepts("pcm-u8") || c.Accepts("pcm-f32le") {
			t.Errorf("%T accepts a foreign codec", c)
		}
	}
	// Only the reading container is a demuxer.
	for _, c := range media.Containers() {
		if _, ok := c.(media.DemuxContainer); ok != (c.Name() == aiff.Name) && strings.HasPrefix(c.Name(), "aif") {
			t.Errorf("container %q demux = %v", c.Name(), ok)
		}
	}
}

func TestMappingsRoundTrip(t *testing.T) {
	for _, c := range encodeCases() {
		var m media.Mapping
		for _, cand := range media.Mappings(c.container.Name()) {
			if cand.Codec() == c.codec {
				m = cand
			}
		}
		if m == nil {
			t.Fatalf("%s: no mapping", c)
		}
		s := media.Stream{Codec: c.codec, Format: c.format, TimeBase: c.format.RateHz}
		native, planes, err := m.Describe(s)
		if err != nil {
			t.Fatalf("%s: describe: %v", c, err)
		}
		if !slices.Equal(planes, func() []int {
			p := make([]int, len(c.format.Layout))
			for i := range p {
				p[i] = i
			}
			return p
		}()) {
			t.Errorf("%s: planes = %v", c, planes)
		}
		if c.container.Name() == aiff.Name {
			got, match := m.Identify(native)
			if match != media.Matched || got.Codec != c.codec || got.Format.Encoding != c.format.Encoding {
				t.Errorf("%s: identify %+v = %+v, %v", c, native, got, match)
			}
		}
	}
	m := media.Mappings("aifc")[0]
	if _, _, err := m.Describe(media.Stream{Codec: "flac"}); err == nil {
		t.Error("describe accepted a foreign codec")
	}
}
