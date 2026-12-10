package vorbis_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/vorbis"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

var float32PCM = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// source is what a container hands over.
type source struct {
	name    string
	data    []byte
	headers [3][]byte
	packets [][]byte // Audio packets.
	end     int64    // The final granule of an Ogg stream, or -1.
}

// demuxSource reads the Vorbis stream of a file with its container.
func demuxSource(t testing.TB, c media.DemuxContainer, name string) source {
	t.Helper()
	data := readFile(t, name)
	d, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = d.Close() }()
	headers, err := vorbis.Headers(d.Streams()[0].Config)
	if err != nil {
		t.Fatal(err)
	}
	s := source{name: name, data: data, end: -1}
	for i := range headers {
		s.headers[i] = bytes.Clone(headers[i])
	}
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return s
		}
		if err != nil {
			t.Fatal(err)
		}
		s.packets = append(s.packets, bytes.Clone(p.Data))
		if p.End != media.NoTime {
			s.end = p.End
		}
	}
}

func oggSource(t testing.TB, name string) source { return demuxSource(t, ogg.Container{}, name) }

func matroskaSource(t testing.TB, name string) source {
	return demuxSource(t, matroska.Container{}, name)
}

func sources(t testing.TB) []source {
	return []source{
		oggSource(t, "vorbis-stereo.ogg"),
		oggSource(t, "vorbis-51.ogg"),
		matroskaSource(t, "vorbis-stereo.webm"),
	}
}

func decodePackets(t testing.TB, s source, d media.PacketDecoder) [][]int32 {
	t.Helper()
	out := make([][]int32, len(d.PCMFormat().Layout))
	emit := func(b audio.Block) error {
		buf, ok := b.(audio.Buffer[int32])
		if !ok {
			t.Fatalf("block of type %T", b)
		}
		for ch := range out {
			out[ch] = append(out[ch], buf[ch]...)
		}
		return nil
	}
	for i, p := range s.packets {
		if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if err := d.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return out
}

func newDecoder(t testing.TB, s source) media.PacketDecoder {
	t.Helper()
	d, err := vorbis.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: vorbis.ID, Config: vorbis.Config(s.headers)})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDecodeStreams(t *testing.T) {
	for _, s := range sources(t) {
		t.Run(s.name, func(t *testing.T) {
			d := newDecoder(t, s)
			defer func() { _ = d.Close() }()
			got := decodePackets(t, s, d)
			if len(got) != len(d.PCMFormat().Layout) || len(got[0]) == 0 {
				t.Fatalf("decoded %d planes of %d frames", len(got), len(got[0]))
			}
			if s.end >= 0 && int64(len(got[0])) < s.end {
				t.Fatalf("decoded %d frames, the stream ends at granule %d", len(got[0]), s.end)
			}
		})
	}
}

func sameHeaders(a, b [3][]byte) bool {
	return bytes.Equal(a[0], b[0]) && bytes.Equal(a[1], b[1]) && bytes.Equal(a[2], b[2])
}

func TestResetPrimesAgain(t *testing.T) {
	s := sources(t)[0]
	want := decodePackets(t, s, newDecoder(t, s))
	d := newDecoder(t, s)
	decodePackets(t, source{packets: s.packets[:8]}, d)
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	if got := decodePackets(t, s, d); !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
		t.Fatal("decoding after Reset differs from a fresh decoder")
	}
	// After a Reset in the middle, the first packet emits nothing and the
	// rest match the uninterrupted decode.
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	var first int
	emit := func(b audio.Block) error { first += b.Frames(); return nil }
	if err := d.Decode(media.Packet{Data: s.packets[10]}, emit); err != nil || first != 0 {
		t.Fatalf("priming packet emitted %d frames (%v)", first, err)
	}
}

func TestRegistrationPreRollAndErrors(t *testing.T) {
	var found int
	for _, c := range media.Codecs() {
		if c.ID() == vorbis.ID {
			found++
			if _, ok := c.(media.DecodeCodec); !ok {
				t.Error("no decoder")
			}
			if _, ok := c.(media.EncodeCodec); !ok {
				t.Error("no encoder")
			}
		}
	}
	if found != 1 || vorbis.ID != "vorbis" {
		t.Fatalf("registered %d times as %q", found, vorbis.ID)
	}
	s := sources(t)[0]
	d := newDecoder(t, s)
	if p, ok := d.(media.PreRoller); !ok || p.PreRoll() != 2048 {
		t.Fatalf("pre-roll: %v", d)
	}
	config := vorbis.Config(s.headers)
	if _, err := (vorbis.Codec{}).NewDecoder(nil, media.Stream{Config: config}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	for name, config := range map[string][]byte{
		"empty":      nil,
		"truncated":  config[:40],
		"not vorbis": append([]byte{2, 1, 1}, 'a', 'b', 'c'),
	} {
		if _, err := (vorbis.Codec{}).NewDecoder(t.Context(), media.Stream{Config: config}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	headers, err := vorbis.Headers(config)
	if err != nil || !sameHeaders(headers, s.headers) {
		t.Fatalf("Headers: %v", err)
	}
	long := [3][]byte{bytes.Repeat([]byte{1}, 600), {2}, bytes.Repeat([]byte{3}, 300)}
	if got, err := vorbis.Headers(vorbis.Config(long)); err != nil || !sameHeaders(got, long) {
		t.Fatalf("laced lengths of 255 and more: %v", err)
	}
}

// signal returns deterministic planes with a different tone per channel.
func signal(channels, frames, rate int) audio.Buffer[float32] {
	out := make(audio.Buffer[float32], channels)
	seed := uint32(777)
	for ch := range out {
		out[ch] = make([]float32, frames)
		for i := range out[ch] {
			seed = seed*1664525 + 1013904223
			noise := float64(int32(seed)) / (1 << 31) * 0.05
			out[ch][i] = float32(0.4*math.Sin(2*math.Pi*float64(330*(ch+1))*float64(i)/float64(rate)) + noise)
		}
	}
	return out
}

func feed(t testing.TB, pcm audio.Buffer[float32], chunk int, write func(audio.Buffer[float32]) error) {
	t.Helper()
	frames := pcm.Frames()
	if chunk <= 0 {
		chunk = max(frames, 1)
	}
	for at := 0; at < frames; at += chunk {
		end := min(at+chunk, frames)
		block := make(audio.Buffer[float32], len(pcm))
		for ch := range pcm {
			block[ch] = pcm[ch][at:end]
		}
		if err := write(block); err != nil {
			t.Fatal(err)
		}
	}
}

type packet struct {
	media.Packet
	data []byte
}

func newEncode(t testing.TB, c vorbis.Codec, format audio.Format, pcm audio.Buffer[float32], chunk int, m tag.Metadata) (media.Stream, media.Stream, []packet) {
	t.Helper()
	e, err := c.NewEncoder(t.Context(), format, media.EncodeOptions{Frames: int64(pcm.Frames()), FramesKnown: true, Metadata: m})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	before := e.Stream()
	var out []packet
	emit := func(p media.Packet) error {
		out = append(out, packet{Packet: p, data: bytes.Clone(p.Data)})
		return nil
	}
	feed(t, pcm, chunk, func(b audio.Buffer[float32]) error { return e.Encode(b, emit) })
	if err := e.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return before, e.Stream(), out
}

func TestEncodeStream(t *testing.T) {
	surround := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackLeft, audio.BackRight}
	meta := tag.NewMetadata([]tag.SourceTag{{Namespace: "vorbis", Name: "TITLE", Key: tag.Title, Values: []string{"Tone"}}}, nil)
	for _, tc := range []struct {
		name    string
		rate    int
		layout  audio.Layout
		frames  int
		chunk   int
		quality float64
	}{
		{"mono empty", 44100, audio.MonoLayout, 0, 0, 0},
		{"mono one frame", 44100, audio.MonoLayout, 1, 0, 0},
		{"mono one block", 22050, audio.MonoLayout, 512, 0, 0},
		{"stereo default", 44100, audio.StereoLayout, 30000, 1000, 0},
		{"stereo exact blocks", 48000, audio.StereoLayout, 4096, 0, 0},
		{"stereo quality -1", 44100, audio.StereoLayout, 12347, 333, -1},
		{"stereo quality 6", 44100, audio.StereoLayout, 12347, 0, 6},
		{"stereo quality 10", 32000, audio.StereoLayout, 9000, 1, 10},
		{"stereo reversed planes", 44100, audio.Layout{audio.FrontRight, audio.FrontLeft}, 7000, 512, 0},
		{"5.1", 48000, surround, 20000, 4096, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{RateHz: tc.rate, Layout: tc.layout, Encoding: float32PCM}
			pcm := signal(len(tc.layout), tc.frames, tc.rate)
			before, after, got := newEncode(t, vorbis.Codec{Quality: tc.quality}, format, pcm, tc.chunk, meta)
			headers, err := vorbis.Headers(after.Config)
			if err != nil || !bytes.HasPrefix(headers[0], []byte("\x01vorbis")) || !bytes.Equal(before.Config, after.Config) {
				t.Fatalf("headers differ (%v)", err)
			}
			var coded, presented int64
			for i, p := range got {
				if p.PTS != coded || !p.Sync || p.Offset != -1 || p.Stream != 0 {
					t.Fatalf("packet %d: %+v", i, p.Packet)
				}
				if i == 0 && (p.Duration != 0 || p.TrimEnd != 0) {
					t.Fatalf("priming packet: %+v", p.Packet)
				}
				if p.TrimEnd < 0 || p.TrimEnd > p.Duration || (i < len(got)-1 && p.TrimEnd != 0) {
					t.Fatalf("packet %d trim %d of %d", i, p.TrimEnd, p.Duration)
				}
				coded += p.Duration
				presented += p.Duration - p.TrimEnd
			}
			if got[len(got)-1].End != int64(tc.frames) {
				t.Fatalf("final granule %d, input %d", got[len(got)-1].End, tc.frames)
			}
			if before.Frames != media.NoTime || after.Frames != int64(tc.frames) || presented != after.Frames ||
				after.PreSkip != 0 || after.TimeBase != tc.rate || after.Codec != vorbis.ID {
				t.Fatalf("stream %+v, presented %d", after, presented)
			}
			if f := after.Format; f.RateHz != tc.rate || len(f.Layout) != len(tc.layout) {
				t.Fatalf("format %+v", f)
			}
			if after.Metadata.Title() != "Tone" {
				t.Fatalf("stream metadata %q", after.Metadata.Title())
			}
		})
	}
}

// The packets decode to the input length once the last trim applies.
func TestEncodedPacketsDecode(t *testing.T) {
	format := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: float32PCM}
	pcm := signal(2, 20001, 44100)
	_, stream, packets := newEncode(t, vorbis.Codec{}, format, pcm, 777, tag.Metadata{})
	d, err := vorbis.Codec{}.NewDecoder(t.Context(), media.Stream{Config: stream.Config})
	if err != nil {
		t.Fatal(err)
	}
	var frames int64
	var energy float64
	for _, p := range packets {
		p.Data = p.data
		if err := d.Decode(p.Packet, func(b audio.Block) error {
			frames += int64(b.Frames())
			for _, v := range b.(audio.Buffer[int32])[0] {
				energy += float64(v) * float64(v)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := frames - packets[len(packets)-1].TrimEnd; got != stream.Frames {
		t.Fatalf("decoded %d frames, want %d", got, stream.Frames)
	}
	if energy/float64(frames) < 1e6 {
		t.Fatalf("decoded signal is nearly silent: %g", energy/float64(frames))
	}
}

func TestEncoderValidation(t *testing.T) {
	ctx := t.Context()
	good := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: float32PCM}
	for name, format := range map[string]audio.Format{
		"int16":         {RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		"no rate":       {Layout: audio.StereoLayout, Encoding: float32PCM},
		"nine planes":   {RateHz: 44100, Layout: audio.LayoutFromMask(9, 0), Encoding: float32PCM},
		"wrong speaker": {RateHz: 44100, Layout: audio.Layout{audio.FrontLeft, audio.BackRight}, Encoding: float32PCM},
	} {
		if _, err := (vorbis.Codec{}).NewEncoder(ctx, format, media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, q := range []float64{-1.5, 10.5, math.NaN()} {
		if _, err := (vorbis.Codec{Quality: q}).NewEncoder(ctx, good, media.EncodeOptions{}); !errors.Is(err, media.ErrUnsupportedOption) {
			t.Errorf("quality %g: %v", q, err)
		}
	}
	if _, err := (vorbis.Codec{}).NewEncoder(nil, good, media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (vorbis.Codec{}).NewEncoder(cancelled, good, media.EncodeOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if _, err := (vorbis.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{Frames: math.MaxInt64, FramesKnown: true}); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("frame count: %v", err)
	}
	e, _ := (vorbis.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{})
	sink := func(media.Packet) error { return nil }
	if err := e.Encode(audio.Buffer[int32]{{1}, {1}}, sink); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong block type: %v", err)
	}
	if err := e.Encode(audio.Buffer[float32]{{1}}, sink); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong plane count: %v", err)
	}
	if err := e.Flush(sink); err != nil {
		t.Fatal(err)
	}
	if err := e.Flush(sink); err != nil {
		t.Errorf("second flush: %v", err)
	}
	if err := e.Encode(audio.Buffer[float32]{{1}, {1}}, sink); err == nil {
		t.Error("encode after flush")
	}
	boom := errors.New("boom")
	e, _ = (vorbis.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{})
	if err := e.Encode(signal(2, 2048, 44100), func(media.Packet) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("emit error: %v", err)
	}
	// Strict metadata the comments cannot hold fails.
	bad := tag.NewMetadata([]tag.SourceTag{{Namespace: "id3", Name: "TXXX", Values: []string{"x"}}}, nil)
	if _, err := (vorbis.Codec{}).NewEncoder(ctx, good, media.EncodeOptions{Metadata: bad, Strict: true}); !errors.Is(err, media.ErrUnsupportedOption) {
		t.Errorf("strict metadata: %v", err)
	}
}

func BenchmarkDecode(b *testing.B) {
	s := oggSource(b, "vorbis-stereo.ogg")
	b.Run("new", func(b *testing.B) {
		d := newDecoder(b, s)
		emit := func(audio.Block) error { return nil }
		b.ReportAllocs()
		for b.Loop() {
			_ = d.Reset()
			for _, p := range s.packets {
				if err := d.Decode(media.Packet{Data: p}, emit); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}

func BenchmarkEncode(b *testing.B) {
	format := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: float32PCM}
	pcm := signal(2, 44100, 44100)
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			e, err := vorbis.Codec{}.NewEncoder(b.Context(), format, media.EncodeOptions{})
			if err != nil {
				b.Fatal(err)
			}
			sink := func(media.Packet) error { return nil }
			if err := e.Encode(pcm, sink); err != nil {
				b.Fatal(err)
			}
			if err := e.Flush(sink); err != nil {
				b.Fatal(err)
			}
		}
	})
}
