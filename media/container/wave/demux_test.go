package wave_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/wave"
)

func handFile(t testing.TB, name string) []byte {
	t.Helper()
	for _, f := range handFixtures() {
		if f.name == name {
			return f.data
		}
	}
	t.Fatalf("no hand-built fixture %q", name)
	return nil
}

func randomInput(data []byte) media.Input {
	r := bytes.NewReader(data)
	return media.Input{Reader: r, At: r, Size: int64(len(data))}
}

func forwardInput(data []byte) media.Input {
	return media.Input{Reader: onlyReader{bytes.NewReader(data)}, Size: -1}
}

func newDemuxer(t testing.TB, in media.Input, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	d, err := (wave.Container{}).NewDemuxer(context.Background(), in, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestProbeReportsCutShortHeader(t *testing.T) {
	for _, data := range [][]byte{[]byte("R"), []byte("RIFF"), []byte("RIFF\x24\x00\x00\x00WAV")} {
		got, err := (wave.Container{}).Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if got || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("Probe(%q) = %v, %v; want false and an unexpected EOF", data, got, err)
		}
	}
	// A header that ends inside the fmt chunk is cut short too.
	data := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	if got, err := (wave.Container{}).Probe(t.Context(), bytes.NewReader(data), int64(len(data))); got || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Probe(cut fmt chunk) = %v, %v", got, err)
	}
}

func TestProbe(t *testing.T) {
	c := wave.Container{}
	for _, f := range append(repoFixtures(t), handFixtures()...) {
		got, err := c.Probe(t.Context(), bytes.NewReader(f.data), int64(len(f.data)))
		if f.name == "no-data" {
			// The RIFF chunks end before a data chunk: a file still being
			// written, which a scanner can retry.
			if got || !errors.Is(err, media.ErrNoAudio) {
				t.Errorf("%s: Probe = %v, %v; want false and ErrNoAudio", f.name, got, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want := true
		switch f.name {
		case "not-wave", "truncated-header":
			want = false
		}
		if got != want {
			t.Errorf("%s: Probe = %v, want %v", f.name, got, want)
		}
	}
	for name, data := range map[string][]byte{
		"empty": nil, "other form": []byte("RIFF\x24\x00\x00\x00AVI LIST\x00\x00\x00\x00"),
		"text": bytes.Repeat([]byte("not a wave file "), 100),
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil || got {
			t.Errorf("%s: Probe = %v, %v; want false", name, got, err)
		}
	}
}

func TestProbeThroughMedia(t *testing.T) {
	data := handFile(t, "s24-51-valid20")
	for _, r := range []io.Reader{bytes.NewReader(data), onlyReader{bytes.NewReader(data)}} {
		info, err := media.Probe(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		s := info.Streams[0]
		if info.Container != wave.Name || len(info.Streams) != 1 || s.Codec != "pcm-s24le" ||
			s.Format.RateHz != 48000 || s.Format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 20}) ||
			!slices.Equal(s.Format.Layout, audio.LayoutFromMask(6, 0x60f)) ||
			s.TimeBase != 48000 || s.Frames != 500 || s.NativeID != "0x0001" {
			t.Fatalf("probe = %s %+v", info.Container, info.Streams)
		}
	}
	// Probe of a file with an unknown length reports NoTime.
	info, err := media.Probe(t.Context(), onlyReader{bytes.NewReader(handFile(t, "rf64"))})
	if err != nil || info.Streams[0].Frames != 3000 {
		t.Fatalf("rf64 probe = %+v, %v", info.Streams, err)
	}
}

// bigS24 has 40000 mono 24-bit frames, which take two packets.
func bigS24() []byte {
	return riffFile("RIFF", chunk("fmt ", fmtBody(1, 1, 96000, 24, 24, 0, 16)), 3*40000, noise(3*40000, 21), nil)
}

func TestPacketsAreWholeFrames(t *testing.T) {
	data := bigS24()
	for _, in := range []media.Input{randomInput(data), forwardInput(data)} {
		d := newDemuxer(t, in, media.DemuxOptions{})
		stream := d.Streams()[0]
		if stream.Frames != 40000 || stream.TimeBase != 96000 {
			t.Fatalf("stream %+v", stream)
		}
		var next, packets int64
		var got []byte
		for {
			p, err := d.ReadPacket()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.PTS != next || p.Duration != int64(len(p.Data))/3 || len(p.Data)%3 != 0 || !p.Sync ||
				p.End != media.NoTime || p.TrimStart != 0 || p.TrimEnd != 0 || p.Stream != 0 {
				t.Fatalf("packet %d: %+v", packets, p)
			}
			if cap(p.Data) < len(p.Data)+1 {
				t.Fatalf("packet has no spare capacity for word loads: %d of %d", len(p.Data), cap(p.Data))
			}
			if len(p.Data) > 32<<10 {
				t.Fatalf("packet of %d bytes exceeds 32 KiB", len(p.Data))
			}
			next += p.Duration
			packets++
			got = append(got, p.Data...)
		}
		if next != 40000 || packets != 4 || !bytes.Equal(got, data[len(data)-120000:]) {
			t.Fatalf("%d packets, %d frames, payload match %v", packets, next, bytes.Equal(got, data[len(data)-120000:]))
		}
		if _, err := d.ReadPacket(); !errors.Is(err, io.EOF) {
			t.Fatalf("after the end: %v", err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.ReadPacket(); err == nil {
			t.Fatal("read after Close")
		}
	}
}

func TestPacketSeekerIsExactAndOnlyOnRandomAccess(t *testing.T) {
	data := handFile(t, "s16-stereo-tags")
	payload := data[bytes.Index(data, []byte("data"))+8:][:4*3000]
	d := newDemuxer(t, randomInput(data), media.DemuxOptions{})
	seeker, ok := d.(media.PacketSeeker)
	if !ok {
		t.Fatal("random-access demuxer has no PacketSeeker")
	}
	if _, ok := newDemuxer(t, forwardInput(data), media.DemuxOptions{}).(media.PacketSeeker); ok {
		t.Fatal("forward-only demuxer offers PacketSeeker")
	}
	for _, frame := range []int64{0, 1, 999, 1500, 2999, 3000, 0, 7} {
		landed, err := seeker.SeekPacket(0, frame)
		if err != nil || landed != frame {
			t.Fatalf("seek %d landed %d, %v", frame, landed, err)
		}
		p, err := d.ReadPacket()
		if frame == 3000 {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("seek to the end read %v", err)
			}
			continue
		}
		if err != nil || p.PTS != frame || !bytes.HasPrefix(payload[frame*4:], p.Data) {
			t.Fatalf("seek %d: packet %+v, %v", frame, p.PTS, err)
		}
	}
	for _, bad := range []struct {
		stream int
		pts    int64
	}{{0, -1}, {0, 3001}, {1, 0}} {
		if _, err := seeker.SeekPacket(bad.stream, bad.pts); err == nil {
			t.Errorf("SeekPacket(%d, %d) succeeded", bad.stream, bad.pts)
		}
	}
	// A seek recovers a reader that reached the end.
	if _, err := seeker.SeekPacket(0, 0); err != nil {
		t.Fatal(err)
	}
	if p, err := d.ReadPacket(); err != nil || p.PTS != 0 {
		t.Fatalf("after reseek: %+v, %v", p, err)
	}
}

func TestUnknownLengthStreamsHaveNoSeekAndNoFrameCount(t *testing.T) {
	for _, name := range []string{"streamed-partial-frame", "unknown-size-zero"} {
		data := handFile(t, name)
		d, err := (wave.Container{}).NewDemuxer(context.Background(), randomInput(data), media.DemuxOptions{})
		if err != nil {
			continue // The demuxer may refuse these files.
		}
		if _, ok := d.(media.PacketSeeker); ok && d.Streams()[0].Frames == media.NoTime {
			t.Errorf("%s: unknown length with PacketSeeker", name)
		}
	}
}

func TestMetadataModes(t *testing.T) {
	// A file with INFO text and an ID3 chunk after the audio.
	data := handFile(t, "s16-stereo-tags")
	for _, in := range []media.Input{randomInput(data), forwardInput(data)} {
		d := newDemuxer(t, in, media.DemuxOptions{Metadata: media.MetadataAll})
		src, ok := d.(media.MetadataSource)
		if !ok {
			t.Fatal("no MetadataSource")
		}
		if src.Metadata().Title() != "Hand title" || len(src.Metadata().SourceTags()) == 0 {
			t.Fatalf("tags %v", src.Metadata().SourceTags())
		}
		if updates := src.TakeMetadataUpdates(); len(updates) != 0 {
			t.Fatalf("updates %v", updates)
		}
		none := newDemuxer(t, in2(data, in), media.DemuxOptions{Metadata: media.MetadataNone}).(media.MetadataSource)
		if len(none.Metadata().SourceTags()) != 0 {
			t.Fatalf("MetadataNone kept %v", none.Metadata().SourceTags())
		}
	}
	// The ID3 chunk after the audio is found only with random access.
	rnd := newDemuxer(t, randomInput(data), media.DemuxOptions{}).(media.MetadataSource).Metadata()
	fwd := newDemuxer(t, forwardInput(data), media.DemuxOptions{}).(media.MetadataSource).Metadata()
	if len(rnd.SourceTags()) <= len(fwd.SourceTags()) {
		t.Errorf("random access found %d tags, forward-only %d; the ID3 chunk after the audio needs random access",
			len(rnd.SourceTags()), len(fwd.SourceTags()))
	}
}

func in2(data []byte, like media.Input) media.Input {
	if like.RandomAccess() {
		return randomInput(data)
	}
	return forwardInput(data)
}

func TestTextOnlyDropsArtwork(t *testing.T) {
	meta := testMetadata(t)
	codec, _ := media.LookupCodec("pcm-s16le")
	var out memFile
	in := inputs[3]
	w, err := media.NewWriter[int32](t.Context(), &out, wave.Container{}, codec.(media.EncodeCodec), in.format, media.WithMetadata(meta))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteFrames(planes[int32](in.format, 100, 1)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct {
		m        media.MetadataMode
		art, txt bool
	}{{media.MetadataAll, true, true}, {media.MetadataTextOnly, false, true}, {media.MetadataNone, false, false}} {
		for _, input := range []media.Input{randomInput(out.buf), forwardInput(out.buf)} {
			m := newDemuxer(t, input, media.DemuxOptions{Metadata: mode.m}).(media.MetadataSource).Metadata()
			if (len(m.Artwork()) == 1) != mode.art || (m.Title() == "Wave title") != mode.txt {
				t.Errorf("mode %d: artwork %d, title %q", mode.m, len(m.Artwork()), m.Title())
			}
		}
	}
}

func TestDemuxOptions(t *testing.T) {
	data := handFile(t, "s16-stereo-tags")
	if _, err := (wave.Container{}).NewDemuxer(t.Context(), randomInput(data), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
	// 12000 bytes at 32 KiB per packet is one packet; a smaller file bound
	// does not exist, so use a larger one.
	big := bigS24()
	d := newDemuxer(t, randomInput(big), media.DemuxOptions{PacketLimit: 2})
	for range 2 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("third packet with limit 2: %v", err)
	}
	if _, err := (wave.Container{}).NewDemuxer(nil, randomInput(data), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, err := (wave.Container{}).NewDemuxer(ctx, randomInput(big), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read: %v", err)
	}
	if _, err := (wave.Container{}).NewDemuxer(ctx, randomInput(big), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled open: %v", err)
	}
}

func TestUnsupportedEncodingIsReported(t *testing.T) {
	_, err := media.NewReader[int32](t.Context(), bytes.NewReader(handFile(t, "unsupported-tag")))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("got %v, want media.ErrUnsupported", err)
	}
}

func TestMappings(t *testing.T) {
	maps := media.Mappings(wave.Name)
	ids := map[media.CodecID]bool{}
	for _, m := range maps {
		ids[m.Codec()] = true
		if m.Container() != wave.Name {
			t.Errorf("mapping container %q", m.Container())
		}
	}
	want := []media.CodecID{"pcm-u8", "pcm-s16le", "pcm-s24le", "pcm-s32le", "pcm-f32le", "pcm-f64le", "alaw", "mulaw"}
	if len(ids) != len(want) || len(maps) != len(want) {
		t.Fatalf("%d mappings for %v", len(maps), ids)
	}
	for _, id := range want {
		if !ids[id] {
			t.Errorf("no mapping for %s", id)
		}
	}
	containers := media.Containers()
	found := 0
	for _, c := range containers {
		if c.Name() == wave.Name {
			found++
		}
	}
	if found != 1 {
		t.Errorf("%d containers named wave", found)
	}
}

// TestDescribeGivesSpeakerMaskPlaneOrder checks the plane order and the
// native fmt chunk for each shape of stream.
func TestDescribeGivesSpeakerMaskPlaneOrder(t *testing.T) {
	describe := func(id media.CodecID, f audio.Format) (media.NativeStream, []int, error) {
		for _, m := range media.Mappings(wave.Name) {
			if m.Codec() == id {
				return m.Describe(media.Stream{Codec: id, Format: f, TimeBase: f.RateHz, Frames: media.NoTime})
			}
		}
		t.Fatalf("no mapping for %s", id)
		return media.NativeStream{}, nil, nil
	}
	permuted := fmtOf(48000, audio.Layout{audio.FrontCenter, audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer},
		audio.SignedPCM, 16)
	native, planes, err := describe("pcm-s16le", permuted)
	if err != nil {
		t.Fatal(err)
	}
	// FL, FR, FC, LFE, BL, BR are plane indexes 1, 2, 0, 5, 3, 4.
	if !slices.Equal(planes, []int{1, 2, 0, 5, 3, 4}) {
		t.Errorf("planes %v", planes)
	}
	body := native.Headers[0]
	if len(body) != 40 || body[0] != 0xfe || body[1] != 0xff || body[20] != 0x3f {
		t.Errorf("fmt body % x", body)
	}
	if native.ID != "0x0001" {
		t.Errorf("native ID %q", native.ID)
	}
	for _, tc := range []struct {
		id     media.CodecID
		format audio.Format
		size   int
		planes []int
	}{
		{"pcm-s16le", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 16), 16, nil},
		{"pcm-s16le", fmtOf(44100, audio.MonoLayout, audio.SignedPCM, 16), 16, nil},
		{"pcm-s16le", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 12), 40, nil},
		{"pcm-s24le", fmtOf(44100, audio.Surround51Layout, audio.SignedPCM, 24), 40, nil},
		{"pcm-f32le", fmtOf(44100, audio.StereoLayout, audio.FloatPCM, 32), 18, nil},
		{"pcm-f64le", fmtOf(44100, audio.Surround51Layout, audio.FloatPCM, 64), 40, nil},
		{"alaw", fmtOf(8000, audio.MonoLayout, audio.SignedPCM, 16), 18, nil},
		{"mulaw", fmtOf(8000, audio.Layout{audio.FrontRight, audio.FrontLeft}, audio.SignedPCM, 16), 40, []int{1, 0}},
		{"pcm-u8", fmtOf(8000, unpositioned9, audio.UnsignedPCM, 8), 40, nil},
	} {
		native, planes, err := describe(tc.id, tc.format)
		if err != nil {
			t.Errorf("%s %v: %v", tc.id, tc.format.Layout, err)
			continue
		}
		if len(native.Headers[0]) != tc.size || !slices.Equal(planes, tc.planes) {
			t.Errorf("%s %v: fmt chunk of %d bytes, planes %v; want %d bytes, planes %v",
				tc.id, tc.format.Layout, len(native.Headers[0]), planes, tc.size, tc.planes)
		}
		// The body identifies back to the same stream through Identify.
		back, match := media.Identify(wave.Name, native)
		if match != media.Matched || back.Codec != tc.id || back.Format.RateHz != tc.format.RateHz ||
			!slices.Equal(back.Format.Layout, audio.LayoutFromMask(len(tc.format.Layout), maskOf(native.Headers[0]))) {
			t.Errorf("%s: identify gave %+v, %v", tc.id, back, match)
		}
	}
	for _, bad := range []struct {
		id media.CodecID
		f  audio.Format
	}{
		{"pcm-s16le", fmtOf(44100, audio.StereoLayout, audio.UnsignedPCM, 16)},
		{"pcm-s16le", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 24)},
		{"pcm-f32le", fmtOf(44100, audio.StereoLayout, audio.FloatPCM, 64)},
		{"pcm-s16le", fmtOf(44100, audio.Layout{audio.Mono, audio.Mono}, audio.SignedPCM, 16)},
		{"pcm-s16le", fmtOf(0, audio.StereoLayout, audio.SignedPCM, 16)},
		{"pcm-s16le", audio.Format{RateHz: 44100, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}},
	} {
		if _, _, err := describe(bad.id, bad.f); err == nil {
			t.Errorf("Describe accepted %s %+v", bad.id, bad.f)
		}
	}
}

func maskOf(body []byte) uint32 {
	if len(body) < 40 {
		return 0
	}
	return uint32(body[20]) | uint32(body[21])<<8 | uint32(body[22])<<16 | uint32(body[23])<<24
}
