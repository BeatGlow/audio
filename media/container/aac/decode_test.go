package aac_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
	adtsmux "github.com/BeatGlow/audio/media/container/aac"
	"github.com/BeatGlow/audio/tag"
)

func TestPackets(t *testing.T) {
	for _, f := range fixtures(t) {
		if f.raw == nil {
			continue
		}
		t.Run(f.name, func(t *testing.T) {
			for _, forward := range []bool{false, true} {
				var in media.Input
				if forward {
					in = media.Input{Reader: onlyReader{bytes.NewReader(f.data)}, Size: -1}
				} else {
					in = media.Input{Reader: bytes.NewReader(f.data), At: bytes.NewReader(f.data), Size: int64(len(f.data))}
				}
				d, err := adtsmux.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{})
				if err != nil {
					t.Fatal(err)
				}
				s := d.Streams()
				if len(s) != 1 || s[0].Codec != "aac" || len(s[0].Config) != 2 {
					t.Fatalf("streams %+v", s)
				}
				if s[0].TimeBase != s[0].Format.RateHz || s[0].Frames != media.NoTime {
					t.Fatalf("stream %+v", s[0])
				}
				var offset int64
				for i, want := range f.raw {
					p, err := d.ReadPacket()
					if err != nil {
						t.Fatalf("packet %d: %v", i, err)
					}
					if !bytes.Equal(p.Data, want) || p.PTS != int64(i)*1024 || p.Duration != 1024 || !p.Sync || p.Offset != offset {
						t.Fatalf("packet %d: %d bytes pts %d offset %d", i, len(p.Data), p.PTS, p.Offset)
					}
					h, _ := mpeg4audio.ParseADTS(f.data[offset:])
					offset += int64(h.FrameLength)
				}
				if _, err := d.ReadPacket(); err != io.EOF {
					t.Fatalf("after the last packet: %v", err)
				}
				if _, ok := d.(media.PacketSeeker); ok {
					t.Fatal("ADTS must not seek")
				}
				_ = d.Close()
			}
		})
	}
}

func TestStreamConfigMatchesTheEncoder(t *testing.T) {
	// The ASC from a header equals the one the encoder and MP4 files carry.
	for _, f := range fixtures(t) {
		if f.raw == nil || f.asc[0]>>3 != 2 || len(f.asc) > 2 {
			continue
		}
		d, err := adtsmux.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(f.data), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Streams()[0].Config; !bytes.Equal(got, f.asc) {
			t.Errorf("%s: config %x, MP4 has %x", f.name, got, f.asc)
		}
	}
}

func TestProbeAndRegistry(t *testing.T) {
	data := readFile(t, "aac-48000.adts")
	c := adtsmux.Container{}
	first, err := mpeg4audio.ParseADTS(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"fixture", data, true},
		{"one header", data[:7], true},
		{"cut in the second header", data[:14], true},
		{"empty", nil, false},
		{"short", data[:6], false},
		{"mp3 sync", []byte("\xff\xfb\x90\x00\x00\x00\x00\x00\x00\x00"), false},
		{"broken second frame", append(append([]byte(nil), data[:first.FrameLength]...), bytes.Repeat([]byte{0}, 20)...), false},
		{"reserved rate", []byte("\xff\xf1\x3c\x80\x01\x00\x00"), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: probe %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
	info, err := media.Probe(t.Context(), bytes.NewReader(data))
	if err != nil || info.Container != adtsmux.Name || len(info.Streams) != 1 || info.Streams[0].Codec != "aac" {
		t.Fatalf("media.Probe: %+v, %v", info, err)
	}
	found := false
	for _, k := range media.Containers() {
		found = found || k.Name() == adtsmux.Name
	}
	if !found || len(media.Mappings(adtsmux.Name)) != 1 {
		t.Fatal("container or mapping not registered")
	}
	if !c.Accepts("aac") || c.Accepts("mp3") {
		t.Fatal("Accepts")
	}
}

// frame builds an ADTS frame.
func frame(t *testing.T, h mpeg4audio.ADTSHeader, payload []byte) []byte {
	t.Helper()
	h.FrameLength = mpeg4audio.ADTSHeaderSize + len(payload)
	h.BufferFullness = mpeg4audio.ADTSVariableBitRateBufferFullness
	head, err := mpeg4audio.BuildADTS(h)
	if err != nil {
		t.Fatal(err)
	}
	return append(head, payload...)
}

func TestUnsupportedHeaders(t *testing.T) {
	good := mpeg4audio.ADTSHeader{Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: 2}
	for name, mutate := range map[string]func(*mpeg4audio.ADTSHeader){
		"main profile": func(h *mpeg4audio.ADTSHeader) { h.Profile = 0 },
		"ltp profile":  func(h *mpeg4audio.ADTSHeader) { h.Profile = 3 },
		"two blocks":   func(h *mpeg4audio.ADTSHeader) { h.NumRawDataBlocks = 1 },
		"no channels":  func(h *mpeg4audio.ADTSHeader) { h.ChannelConfiguration = 0 },
		"7.1":          func(h *mpeg4audio.ADTSHeader) { h.ChannelConfiguration = 7 },
	} {
		h := good
		mutate(&h)
		data := frame(t, h, []byte{1, 2, 3})
		_, err := openNew[int32](t, bytes.NewReader(data))
		if err == nil {
			t.Fatalf("%s: opened", name)
		}
		if !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFormatChangeAndLimits(t *testing.T) {
	a := frame(t, mpeg4audio.ADTSHeader{Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: 1}, []byte{0xe0})
	b := frame(t, mpeg4audio.ADTSHeader{Profile: 1, SamplingFrequencyIndex: 4, ChannelConfiguration: 1}, []byte{0xe0})
	d, err := adtsmux.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(append(append([]byte(nil), a...), b...)), Size: -1}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err == nil || err == io.EOF {
		t.Fatalf("format change: %v", err)
	}
	if _, err := d.ReadPacket(); err == nil || err == io.EOF {
		t.Fatalf("error is not terminal: %v", err)
	}

	data := bytes.Repeat(a, 5)
	d, err = adtsmux.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{PacketLimit: 3})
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
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after close: %v", err)
	}

	if _, err := (adtsmux.Container{}).NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(a), Size: -1}, media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (adtsmux.Container{}).NewDemuxer(ctx, media.Input{Reader: bytes.NewReader(a), Size: -1}, media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if _, err := (adtsmux.Container{}).NewDemuxer(nil, media.Input{Reader: bytes.NewReader(a), Size: -1}, media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Fatalf("nil context: %v", err)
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
	plain := fixtures(t)[0].data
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
