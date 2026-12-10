package truehd_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	truehdmux "github.com/BeatGlow/audio/media/container/truehd"
	"github.com/BeatGlow/audio/tag"
)

func input(data []byte, forward bool) media.Input {
	if forward {
		return media.Input{Reader: onlyReader{bytes.NewReader(data)}, Size: -1}
	}
	return media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
}

func TestPackets(t *testing.T) {
	for _, f := range fixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			for _, forward := range []bool{false, true} {
				d, err := truehdmux.Container{}.NewDemuxer(t.Context(), input(f.data, forward), media.DemuxOptions{})
				if err != nil {
					t.Fatal(err)
				}
				s := d.Streams()
				if len(s) != 1 || s[0].Codec != "truehd" || len(s[0].Config) != 0 || len(s[0].Format.Layout) != f.channels ||
					s[0].TimeBase != f.rate || s[0].Format.RateHz != f.rate || s[0].Frames != media.NoTime || s[0].PreSkip != 0 {
					t.Fatalf("streams %+v", s)
				}
				all := units(t, f.data)
				start, _ := truehd.StreamOffset(f.data[:min(len(f.data), truehd.StreamPrefixSize)])
				offset, pts := int64(start), int64(0)
				var parser truehd.Parser
				var samples int64
				for i := 0; ; i++ {
					p, err := d.ReadPacket()
					if err == io.EOF {
						if i != len(all) {
							t.Fatalf("%d packets for %d access units", i, len(all))
						}
						break
					}
					if err != nil {
						t.Fatalf("packet %d: %v", i, err)
					}
					unit, err := parser.Parse(all[i])
					if err != nil {
						t.Fatal(err)
					}
					if unit.MajorSync {
						samples = int64(unit.Format.SamplesPerAccessUnit)
					}
					if !bytes.Equal(p.Data, all[i]) || p.PTS != pts || p.Duration != samples || p.Sync != unit.MajorSync ||
						p.Offset != offset || p.End != media.NoTime || p.TrimStart != 0 || p.TrimEnd != 0 || p.Stream != 0 {
						t.Fatalf("packet %d: %d bytes pts %d duration %d sync %v offset %d", i, len(p.Data), p.PTS, p.Duration, p.Sync, p.Offset)
					}
					if i == 0 && !p.Sync {
						t.Fatal("the first packet has no major sync")
					}
					offset += int64(len(p.Data))
					pts += p.Duration
				}
				if _, err := d.ReadPacket(); err != io.EOF {
					t.Fatalf("after the last packet: %v", err)
				}
				if _, ok := d.(media.PacketSeeker); ok {
					t.Fatal("a standalone stream must not seek")
				}
				if _, ok := d.(media.StreamLengther); ok {
					t.Fatal("a standalone stream has no frame count")
				}
				_ = d.Close()
			}
		})
	}
}

func TestRestartPointsAreSync(t *testing.T) {
	data := mustBytes(t, "48000-51.thd")
	d, err := truehdmux.Container{}.NewDemuxer(t.Context(), input(data, true), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	syncs := 0
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Sync {
			syncs++
		}
	}
	if syncs != 5 {
		t.Fatalf("%d major syncs, the parser test counts 5", syncs)
	}
}

func TestProbeAndRegistry(t *testing.T) {
	c := truehdmux.Container{}
	thd := mustBytes(t, "48000-51.thd")
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"stream", thd, true},
		{"timestamp", append(timestamp(), thd...), true},
		{"sync word alone", thd[:8], true},
		{"timestamp and sync word", append(timestamp(), thd[:8]...), true},
		{"empty", nil, false},
		{"short", thd[:7], false},
		{"timestamp and short", append(timestamp(), thd[:7]...), false},
		{"zeros", make([]byte, 64), false},
		{"mlp sync", func() []byte { b := bytes.Clone(thd); b[7] = 0xbb; return b }(), false},
		{"wrong timestamp word", func() []byte { b := append(timestamp(), thd...); b[1] = 0x11; return b }(), false},
		{"mp3 sync", []byte("\xff\xfb\x90\x00\x00\x00\x00\x00\x00\x00"), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: probe %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
	for _, f := range fixtures(t) {
		info, err := media.Probe(t.Context(), bytes.NewReader(f.data))
		if err != nil || info.Container != truehdmux.Name || len(info.Streams) != 1 || info.Streams[0].Codec != "truehd" ||
			len(info.Streams[0].Format.Layout) != f.channels {
			t.Fatalf("%s: media.Probe: %+v, %v", f.name, info, err)
		}
	}
	found := false
	for _, k := range media.Containers() {
		found = found || k.Name() == truehdmux.Name
	}
	if !found || len(media.Mappings(truehdmux.Name)) != 1 {
		t.Fatal("container or mapping not registered")
	}
	if _, ok := any(c).(media.MuxContainer); ok {
		t.Fatal("there is no muxer")
	}
	if got := c.Extensions(); len(got) != 2 {
		t.Fatalf("extensions %v", got)
	}
}

func TestMapping(t *testing.T) {
	data := mustBytes(t, "48000-71-objects.thd")
	first := units(t, data)[0]
	native := media.NativeStream{ID: "truehd", Headers: [][]byte{first}}
	m := media.Mappings(truehdmux.Name)[0]
	s, match := m.Identify(native)
	if match != media.Matched || s.Codec != "truehd" || len(s.Format.Layout) != 8 || s.TimeBase != 48000 ||
		s.Format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 24}) {
		t.Fatalf("identify: %+v, %v", s, match)
	}
	back, planes, err := m.Describe(s)
	if err != nil || back.ID != "truehd" || planes != nil || !back.Format.Equal(s.Format) {
		t.Fatalf("describe: %+v %v %v", back, planes, err)
	}
	if _, _, err := m.Describe(media.Stream{Codec: "ac3"}); !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("describe of another codec: %v", err)
	}
	if _, match := m.Identify(media.NativeStream{ID: "truehd"}); match != media.NoMatch {
		t.Fatal("no header")
	}
	if _, match := m.Identify(media.NativeStream{ID: "ac3", Headers: [][]byte{first}}); match != media.NoMatch {
		t.Fatal("another native ID")
	}
	// An access unit without a major sync cannot start a stream.
	if _, match := m.Identify(media.NativeStream{ID: "truehd", Headers: [][]byte{units(t, data)[1]}}); match != media.NoMatch {
		t.Fatal("no major sync")
	}
}

func TestOptionsAndLifecycle(t *testing.T) {
	data := mustBytes(t, "48000-51.thd")
	count := len(units(t, data))
	in := func() media.Input { return media.Input{Reader: bytes.NewReader(data), Size: -1} }

	d, err := truehdmux.Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: 3})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("packet limit: %v", err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("error is not terminal: %v", err)
	}
	d, err = truehdmux.Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: count})
	if err != nil {
		t.Fatal(err)
	}
	for range count {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); err != io.EOF {
		t.Fatalf("at the limit: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after close: %v", err)
	}
	if _, err := (truehdmux.Container{}).NewDemuxer(t.Context(), in(), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (truehdmux.Container{}).NewDemuxer(ctx, in(), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if _, err := (truehdmux.Container{}).NewDemuxer(nil, in(), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
	}
	if _, err := (truehdmux.Container{}).NewDemuxer(t.Context(), media.Input{Size: -1}, media.DemuxOptions{}); err == nil {
		t.Fatal("nil input")
	}
	ctx, cancel = context.WithCancel(t.Context())
	d, err = truehdmux.Container{}.NewDemuxer(ctx, in(), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled between packets: %v", err)
	}
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithPacketLimit(2))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := drain[int32](r, 6); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("reader packet limit: %v", err)
	}
}

func TestUnsupportedErrorsMatchBothSentinels(t *testing.T) {
	data := mustBytes(t, "48000-51.thd")
	mlp := bytes.Clone(data)
	mlp[7] = 0xbb
	for name, in := range map[string][]byte{"FBB": mlp, "zeros": make([]byte, 100), "text": []byte("not audio at all, really")} {
		_, err := media.NewReader[int32](t.Context(), bytes.NewReader(in))
		if !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	rate := bytes.Clone(data)
	rate[8] = rate[8]&15 | 3<<4 // A rate code the decoder refuses, behind a valid CRC? The CRC fails first.
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(rate)); err == nil {
		t.Error("rate code 3 opened")
	}
	// A format change inside a stream ends it with an unsupported error.
	joined := append(bytes.Clone(data), mustBytes(t, "48000-71.thd")...)
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(joined))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	_, end := drain[int32](r, 6)
	if !errors.Is(end, media.ErrUnsupported) {
		t.Fatalf("format change: %v", end)
	}
}

func id3Frames(title string, padding int) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	frame = append(frame, make([]byte, padding)...)
	size := len(frame)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, frame...)
}

func TestLeadingID3(t *testing.T) {
	plain := mustBytes(t, "48000-51.thd")
	tagged := slices.Concat(id3Frames("Leading title", 0), plain)
	for _, forward := range []bool{false, true} {
		name := "random"
		if forward {
			name = "forward"
		}
		t.Run(name, func(t *testing.T) {
			in := func(b []byte) io.Reader {
				if forward {
					return onlyReader{bytes.NewReader(b)}
				}
				return bytes.NewReader(b)
			}
			want, err := media.NewReader[int32](t.Context(), in(plain))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = want.Close() }()
			got, err := media.NewReader[int32](t.Context(), in(tagged))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = got.Close() }()
			if !got.PCMFormat().Equal(want.PCMFormat()) {
				t.Errorf("format %+v, want %+v", got.PCMFormat(), want.PCMFormat())
			}
			var titles []string
			for _, f := range got.Metadata().SourceTags() {
				if f.Key == tag.Title && f.Namespace == "id3" {
					titles = append(titles, f.Values...)
				}
			}
			if !slices.Contains(titles, "Leading title") {
				t.Errorf("titles %v, want Leading title", titles)
			}
			channels := len(want.PCMFormat().Layout)
			a, aErr := drain[int32](want, channels)
			b, bErr := drain[int32](got, channels)
			if errors.Is(aErr, io.EOF) != errors.Is(bErr, io.EOF) || !sameBlocks(a, b) {
				t.Errorf("PCM differs: %d frames, want %d (%v, %v)", len(b[0]), len(a[0]), bErr, aErr)
			}
		})
	}
}
