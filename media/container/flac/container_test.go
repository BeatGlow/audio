package flac_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

func openDemux(t testing.TB, file []byte, forward bool, o media.DemuxOptions) (media.Demuxer, error) {
	t.Helper()
	if forward {
		return flac.Container{}.NewDemuxer(t.Context(), media.Input{Reader: forwardOnly(file), Size: -1}, o)
	}
	r := bytes.NewReader(file)
	return flac.Container{}.NewDemuxer(t.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, o)
}

func TestRegistration(t *testing.T) {
	var found bool
	for _, c := range media.Containers() {
		found = found || c.Name() == flac.Name
	}
	if !found {
		t.Fatal("container not registered")
	}
	if got := (flac.Container{}).Extensions(); !slices.Equal(got, []string{".flac"}) {
		t.Errorf("extensions = %v", got)
	}
	if !(flac.Container{}).Accepts("flac") || (flac.Container{}).Accepts("pcm-s16le") {
		t.Error("Accepts is wrong")
	}
	if got := media.Mappings(flac.Name); len(got) != 1 || got[0].Codec() != "flac" {
		t.Errorf("mappings = %v", got)
	}
}

func TestProbe(t *testing.T) {
	file := sampleFile(t, 5000)
	probe := func(b []byte) bool {
		ok, err := flac.Container{}.Probe(t.Context(), bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !probe(file) {
		t.Error("a FLAC file is not probed")
	}
	if !probe(file[:4]) || !probe(file[:20]) {
		t.Error("a truncated header is not probed")
	}
	for name, b := range map[string][]byte{
		"empty":          nil,
		"short":          []byte("fL"),
		"wave":           []byte("RIFF\x00\x00\x00\x00WAVEfmt "),
		"wrong block":    append([]byte("fLaC\x01\x00\x00\x22"), file[8:42]...),
		"wrong size":     append([]byte("fLaC\x00\x00\x00\x21"), file[8:42]...),
		"bad streaminfo": append(append([]byte("fLaC"), file[4:18]...), make([]byte, 24)...),
	} {
		if probe(b) {
			t.Errorf("%s is probed as FLAC", name)
		}
	}
}

func TestStreamAndMetadata(t *testing.T) {
	f := signedFormat(48000, audio.LayoutFromMask(6, 0x3f), 24)
	in := signal(f, 10_000)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in, media.WithFrameCount(10_000), media.WithMetadata(testMetadata())); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		d, err := openDemux(t, m.buf, forward, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		streams := d.Streams()
		if len(streams) != 1 {
			t.Fatalf("%d streams", len(streams))
		}
		s := streams[0]
		if s.Codec != "flac" || s.NativeID != "flac" || s.TimeBase != 48000 || s.Frames != 10_000 || s.PreSkip != 0 ||
			len(s.Config) != 34 || !slices.Equal(s.Format.Layout, f.Layout) || s.Format.Encoding.Bits != 24 || s.Format.RateHz != 48000 {
			t.Errorf("stream = %+v", s)
		}
		if !bytes.Equal(s.Config, m.buf[8:42]) {
			t.Error("Config is not the STREAMINFO body")
		}
		src, ok := d.(media.MetadataSource)
		if !ok || src.Metadata().Title() != "A title" || len(src.Metadata().Artwork()) != 1 || src.TakeMetadataUpdates() != nil {
			t.Errorf("metadata = %+v", src.Metadata())
		}
		_, seeker := d.(media.PacketSeeker)
		_, counter := d.(media.StreamLengther)
		if seeker == forward || counter == forward {
			t.Errorf("forward %v: seeker %v, counter %v", forward, seeker, counter)
		}
		_ = d.Close()
	}
}

func TestMetadataModes(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, signal(f, 5000), media.WithMetadata(testMetadata())); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		for mode, want := range map[media.MetadataMode][2]int{
			media.MetadataAll:      {3, 1},
			media.MetadataTextOnly: {3, 0},
			media.MetadataNone:     {0, 0},
		} {
			d, err := openDemux(t, m.buf, forward, media.DemuxOptions{Metadata: mode})
			if err != nil {
				t.Fatal(err)
			}
			md := d.(media.MetadataSource).Metadata()
			if got := [2]int{len(md.SourceTags()), len(md.Artwork())}; got != want {
				t.Errorf("forward %v, mode %d: %v tags and pictures, want %v", forward, mode, got, want)
			}
			// The channel layout survives every mode.
			if !slices.Equal(d.Streams()[0].Format.Layout, f.Layout) {
				t.Errorf("layout = %v", d.Streams()[0].Format.Layout)
			}
			_ = d.Close()
		}
	}
}

func TestOptions(t *testing.T) {
	file := sampleFile(t, 20_000)
	for _, forward := range []bool{false, true} {
		if _, err := openDemux(t, file, forward, media.DemuxOptions{Track: 1, TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
			t.Errorf("track selection: %v", err)
		}
		d, err := openDemux(t, file, forward, media.DemuxOptions{PacketLimit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := d.ReadPacket(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
			t.Errorf("packet limit: %v", err)
		}

		// Cancellation stops reading, and opening.
		ctx, cancel := context.WithCancel(context.Background())
		in := media.Input{Reader: forwardOnly(file), Size: -1}
		r := bytes.NewReader(file)
		if !forward {
			in = media.Input{Reader: r, At: r, Size: int64(len(file))}
		}
		d, err = flac.Container{}.NewDemuxer(ctx, in, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled read: %v", err)
		}
		if _, err := (flac.Container{}).NewDemuxer(ctx, in, media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled open: %v", err)
		}
	}
	//lint:ignore SA1012 A nil context is the case under test.
	if _, err := (flac.Container{}).NewDemuxer(nil, media.Input{}, media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
}

func TestSeekPacketLandsOnFrames(t *testing.T) {
	file := sampleFile(t, 30_000)
	frames := splitFrames(t, file)
	d, err := openDemux(t, file, false, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	seeker := d.(media.PacketSeeker)
	for _, c := range []struct{ target, landed int64 }{
		{0, 0}, {1, 0}, {4095, 0}, {4096, 4096}, {4097, 4096}, {29_999, 28672}, {30_000, 30_000}, {1 << 40, 30_000}, {-5, 0},
	} {
		landed, err := seeker.SeekPacket(0, c.target)
		if err != nil || landed != c.landed {
			t.Fatalf("seek %d landed at %d, %v; want %d", c.target, landed, err, c.landed)
		}
		p, err := d.ReadPacket()
		if c.landed == 30_000 {
			if err != io.EOF {
				t.Errorf("after seeking to the end: %v", err)
			}
			continue
		}
		i := int(c.landed / 4096)
		if err != nil || p.PTS != c.landed || p.Offset != frames[i].offset || !bytes.Equal(p.Data, frames[i].data) {
			t.Fatalf("packet after seek %d = pts %d offset %d, %v", c.target, p.PTS, p.Offset, err)
		}
	}
	if _, err := seeker.SeekPacket(1, 0); err == nil {
		t.Error("seek on a missing stream succeeded")
	}
	if n, ok := d.(media.StreamLengther).StreamLength(0); !ok || n != 30_000 {
		t.Errorf("frame count = %d, %v", n, ok)
	}
	if _, ok := d.(media.StreamLengther).StreamLength(1); ok {
		t.Error("frame count of a missing stream")
	}
}

// TestUnknownLength gives a file whose STREAMINFO has no length, as an
// encoder writing to a pipe makes. The count comes from scanning.
func TestUnknownLength(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 30_000)
	var b bytes.Buffer
	if err := newEncode(t.Context(), struct{ io.Writer }{&b}, f, in); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint64(b.Bytes()[8+10:])&(1<<36-1) != 0 {
		t.Fatal("the length is set")
	}
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if n, ok := r.(audio.FrameCounter).FrameCount(); !ok || n != 30_000 {
		t.Errorf("frame count = %d, %v", n, ok)
	}
	checkSeeks(t, r, in)

	// Forward-only input cannot count.
	fwd, err := media.NewReader[int32](t.Context(), forwardOnly(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fwd.Close() }()
	if c, ok := fwd.(audio.FrameCounter); ok {
		if n, known := c.FrameCount(); known {
			t.Errorf("forward-only count = %d", n)
		}
	}
	if !equalBuffers(drain[int32](t, fwd, 700), in) {
		t.Error("forward-only PCM differs")
	}
}

// TestLargeIndexKeepsEveryOtherFrame builds an index of more than 64K frames
// with tiny blocks, and seeks in it.
func TestLargeIndexKeepsEveryOtherFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a file of 70000 frames")
	}
	f := signedFormat(8000, audio.MonoLayout, 8)
	in := signal(f, 70_000*16)
	// Frames of 16 samples need the reference tool. Without it the block size
	// of 4096 gives a small index, and the test still checks the seeks.
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in); err != nil {
		t.Fatal(err)
	}
	file := m.buf
	if _, err := exec.LookPath("flac"); err == nil {
		file = referenceEncode(t, f, in, "-b", "16", "--lax", "--no-seektable")
	}
	checkDecode(t, file, f, in, false)
}

func TestMappingIdentifyAndDescribe(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, signal(f, 100), media.WithFrameCount(100)); err != nil {
		t.Fatal(err)
	}
	body := m.buf[8:42]
	native := media.NativeStream{ID: "flac", Headers: [][]byte{body}, Format: audio.Format{Layout: audio.StereoLayout}}
	s, match := media.Identify(flac.Name, native)
	if match != media.Matched || s.Codec != "flac" || s.Frames != 100 || s.TimeBase != 44100 ||
		!bytes.Equal(s.Config, body) || s.Format.Encoding.Bits != 16 || s.Format.RateHz != 44100 {
		t.Fatalf("identify = %+v, %v", s, match)
	}
	// An empty layout takes the default of the channel count.
	native.Format.Layout = nil
	if s, match := media.Identify(flac.Name, native); match != media.Matched || !slices.Equal(s.Format.Layout, audio.StereoLayout) {
		t.Errorf("identify without layout = %+v, %v", s, match)
	}
	for name, n := range map[string]media.NativeStream{
		"other id":       {ID: "A_FLAC", Headers: [][]byte{body}},
		"no header":      {ID: "flac"},
		"short header":   {ID: "flac", Headers: [][]byte{body[:30]}},
		"two headers":    {ID: "flac", Headers: [][]byte{body, body}},
		"wrong channels": {ID: "flac", Headers: [][]byte{body}, Format: audio.Format{Layout: audio.MonoLayout}},
		"zero rate":      {ID: "flac", Headers: [][]byte{make([]byte, 34)}},
	} {
		if _, match := media.Identify(flac.Name, n); match == media.Matched {
			t.Errorf("%s matched", name)
		}
	}

	back, planes, err := media.Mappings(flac.Name)[0].Describe(s)
	if err != nil || back.ID != "flac" || len(back.Headers) != 1 || !bytes.Equal(back.Headers[0], body) || planes != nil {
		t.Errorf("describe = %+v, %v, %v", back, planes, err)
	}
	for name, bad := range map[string]media.Stream{
		"codec":   {Codec: "opus", Config: body, Format: f},
		"config":  {Codec: "flac", Config: body[:20], Format: f},
		"bits":    {Codec: "flac", Config: body, Format: signedFormat(44100, audio.StereoLayout, 24)},
		"rate":    {Codec: "flac", Config: body, Format: signedFormat(48000, audio.StereoLayout, 16)},
		"layout":  {Codec: "flac", Config: body, Format: signedFormat(44100, audio.MonoLayout, 16)},
		"kind":    {Codec: "flac", Config: body, Format: audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 16}}},
		"no flac": {},
	} {
		if _, _, err := media.Mappings(flac.Name)[0].Describe(bad); err == nil {
			t.Errorf("describe accepted a stream with a wrong %s", name)
		}
	}
}

// TestLeadingID3 puts the ID3v2.4 tag of the golden id3-prefix case before
// the fixture. The record shows the legacy decoder reading the same audio and
// the same two tags.
func TestLeadingID3(t *testing.T) {
	record := readGolden(t, "fixtures/testdata__mono-levels-16000.flac.txt")
	file, err := os.ReadFile("../../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	for _, f := range [][2]string{{"TIT2", "Golden leading title"}, {"TPE1", "Golden leading artist"}} {
		size := len(f[1]) + 1
		body = append(body, f[0]...)
		body = append(body, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f), 0, 0, 3)
		body = append(body, f[1]...)
	}
	n := len(body)
	tagged := append([]byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}, body...)
	tagged = append(tagged, file...)
	for name, in := range map[string]func() io.Reader{
		"random access": func() io.Reader { return bytes.NewReader(tagged) },
		"forward-only":  func() io.Reader { return forwardOnly(tagged) },
	} {
		t.Run(name, func(t *testing.T) {
			r, err := media.NewReader[int32](t.Context(), in())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if m := r.Metadata(); m.Title() != "Golden leading title" || !slices.Equal(m.Artists(), []string{"Golden leading artist"}) {
				t.Errorf("title %q, artists %v", m.Title(), m.Artists())
			}
			pcm := drain[int32](t, r, 1021)
			var data []byte
			for i := range pcm.Frames() {
				data = binary.LittleEndian.AppendUint32(data, uint32(pcm[0][i]))
			}
			if fmt.Sprint(pcm.Frames()) != "16384" || digest(data) != record["id3-prefix.open"][strings.Index(record["id3-prefix.open"], "sha256=")+7:strings.Index(record["id3-prefix.open"], " close=")] {
				t.Errorf("%d frames, digest %s", pcm.Frames(), digest(data))
			}
		})
	}
	info, err := media.Probe(t.Context(), bytes.NewReader(tagged))
	if err != nil || len(info.Streams) != 1 || info.Streams[0].Codec != flac.CodecFLAC {
		t.Errorf("probe = %+v, %v", info, err)
	}
}
