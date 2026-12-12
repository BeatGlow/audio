package mp3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	mp3core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp3"
)

func randomInput(data []byte) media.Input {
	return media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
}

func forwardInput(data []byte) media.Input {
	return media.Input{Reader: onlyReader{bytes.NewReader(data)}, Size: -1}
}

func openDemuxer(t testing.TB, in media.Input) media.Demuxer {
	t.Helper()
	d, err := (mp3.Container{}).NewDemuxer(t.Context(), in, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type packetCopy struct {
	media.Packet
	data []byte
}

func readAllPackets(t testing.TB, d media.Demuxer) []packetCopy {
	t.Helper()
	var out []packetCopy
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, packetCopy{p, slices.Clone(p.Data)})
	}
}

// stripTag removes leading ID3v2 tags.
func stripTag(data []byte) []byte {
	for bytes.HasPrefix(data, []byte("ID3")) {
		size, _ := tagdata.ID3TagSize(data)
		data = data[size:]
	}
	return data
}

func TestPacketsAreFramesAtTheirOffsets(t *testing.T) {
	all := append(repoFixtures(t), syntheticFixtures(t)...)
	for _, f := range all {
		if f.name == "empty" || f.name == "garbage" || f.name == "lost sync" || f.name == "cut frame" ||
			f.name == "main data exceeds frame" || f.name == "lame truncated" || f.name == "id3v2 then zero padding" {
			continue
		}
		t.Run(f.name, func(t *testing.T) {
			// This container leaves leading tags to the container id3.
			f.data = stripTag(f.data)
			for _, in := range []media.Input{randomInput(f.data), forwardInput(f.data)} {
				d := openDemuxer(t, in)
				s := d.Streams()[0]
				packets := readAllPackets(t, d)
				if len(packets) == 0 {
					t.Fatal("no packets")
				}
				spf := int64(1152)
				if s.Format.RateHz < 32000 {
					spf = 576
				}
				if s.Codec != "mp3" || s.TimeBase != s.Format.RateHz || len(s.Config) != 0 {
					t.Errorf("stream %+v", s)
				}
				var trim int64
				for i, p := range packets {
					if p.PTS != int64(i)*spf || p.Duration != spf || !p.Sync || p.End != media.NoTime || p.TrimStart != 0 {
						t.Fatalf("packet %d: %+v", i, p.Packet)
					}
					if p.TrimEnd < 0 || p.TrimEnd > p.Duration {
						t.Fatalf("packet %d trims %d of %d", i, p.TrimEnd, p.Duration)
					}
					trim += p.TrimEnd
					if p.Offset < 0 || !bytes.Equal(f.data[p.Offset:p.Offset+int64(len(p.data))], p.data) {
						t.Fatalf("packet %d is not the file's bytes at offset %d", i, p.Offset)
					}
					if i > 0 && p.Offset <= packets[i-1].Offset {
						t.Fatalf("packet %d offset %d does not follow %d", i, p.Offset, packets[i-1].Offset)
					}
					info, _, err := mp3core.Parse(p.data, 0)
					if err != nil && !mp3core.IsFreeFormat(p.data) {
						t.Fatalf("packet %d: %v", i, err)
					}
					if err == nil && info.Bytes != len(p.data) {
						t.Fatalf("packet %d holds %d bytes of a %d-byte frame", i, len(p.data), info.Bytes)
					}
				}
				// Frames is the presented length: the packets less both trims.
				if s.Frames != media.NoTime && !s.FramesEstimated {
					total := int64(len(packets))*spf - s.PreSkip - trim
					if s.Frames != total {
						t.Errorf("Frames %d, but the packets present %d", s.Frames, total)
					}
				} else if s.PreSkip != 0 || trim != 0 {
					t.Errorf("trims without a length: PreSkip %d, TrimEnd %d", s.PreSkip, trim)
				}
				_ = d.Close()
			}
		})
	}
}

func TestGaplessTrimsSpreadOverPackets(t *testing.T) {
	// 5000 input frames: 5 frames of audio and one to drain, 1152 samples each.
	data := encoded(t, 44100, 1, 128, 5000)
	d := openDemuxer(t, randomInput(data))
	s := d.Streams()[0]
	packets := readAllPackets(t, d)
	if s.PreSkip != 1057 || s.Frames != 5000 || len(packets) != 6 {
		t.Fatalf("PreSkip %d, Frames %d, %d packets", s.PreSkip, s.Frames, len(packets))
	}
	// The padding is 6*1152 - 528 - 5000 = 1384 samples, of which the decoder
	// delay accounts for 529, which makes 855 left to drop.
	var trims []int64
	for _, p := range packets {
		trims = append(trims, p.TrimEnd)
	}
	if !slices.Equal(trims, []int64{0, 0, 0, 0, 0, 855}) {
		t.Errorf("trims %v", trims)
	}

	// One input sample leaves 1246 samples to drop after the decoder delay,
	// which is more than the last frame holds, so the trim spreads over two
	// packets: 94 in the first and all 1152 of the last.
	data = encoded(t, 44100, 1, 128, 1)
	d = openDemuxer(t, randomInput(data))
	s = d.Streams()[0]
	packets = readAllPackets(t, d)
	trims = nil
	for _, p := range packets {
		trims = append(trims, p.TrimEnd)
	}
	if !slices.Equal(trims, []int64{94, 1152}) || s.Frames != 1 {
		t.Errorf("trims %v, Frames %d", trims, s.Frames)
	}
}

func TestOptions(t *testing.T) {
	data := untagged(10)
	t.Run("track selection", func(t *testing.T) {
		_, err := (mp3.Container{}).NewDemuxer(t.Context(), randomInput(data), media.DemuxOptions{TrackSelected: true})
		if !errors.Is(err, media.ErrTrackSelectionUnsupported) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("packet limit", func(t *testing.T) {
		d, err := (mp3.Container{}).NewDemuxer(t.Context(), randomInput(data), media.DemuxOptions{PacketLimit: 4})
		if err != nil {
			t.Fatal(err)
		}
		for range 4 {
			if _, err := d.ReadPacket(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
			t.Fatalf("fifth packet: %v", err)
		}
		if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
			t.Fatalf("the error is not terminal: %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		d, err := (mp3.Container{}).NewDemuxer(ctx, randomInput(data), media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
			t.Fatalf("read after cancel: %v", err)
		}
		if _, err := (mp3.Container{}).NewDemuxer(ctx, randomInput(data), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("open after cancel: %v", err)
		}
		if _, err := (mp3.Container{}).NewDemuxer(nil, randomInput(data), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
			t.Fatalf("nil context: %v", err)
		}
	})
	t.Run("closed", func(t *testing.T) {
		d := openDemuxer(t, randomInput(data))
		_ = d.Close()
		if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("read after close: %v", err)
		}
	})
	t.Run("no frames", func(t *testing.T) {
		_, err := (mp3.Container{}).NewDemuxer(t.Context(), randomInput(nil), media.DemuxOptions{})
		if !errors.Is(err, mp3core.ErrCorruptStream) {
			t.Fatalf("empty input: %v", err)
		}
	})
	t.Run("a tag frame alone", func(t *testing.T) {
		tagOnly := vbri(0)[:417]
		_, err := (mp3.Container{}).NewDemuxer(t.Context(), randomInput(tagOnly), media.DemuxOptions{})
		if !errors.Is(err, mp3core.ErrCorruptStream) {
			t.Fatalf("a file with only an Info frame: %v", err)
		}
	})
}

func TestSeekPacketLandsOnTheFrame(t *testing.T) {
	data := encoded(t, 44100, 2, 128, 40000)
	d := openDemuxer(t, randomInput(data))
	seeker, ok := d.(media.PacketSeeker)
	if !ok {
		t.Fatal("no packet seeking on a random-access input")
	}
	all := readAllPackets(t, openDemuxer(t, randomInput(data)))
	for _, pts := range []int64{0, 1, 1151, 1152, 5000, 40000, 1 << 40} {
		landed, err := seeker.SeekPacket(0, pts)
		if err != nil {
			t.Fatal(err)
		}
		want := min(pts/1152, int64(len(all)-1))
		if landed != want*1152 {
			t.Fatalf("seek to %d landed on %d, want %d", pts, landed, want*1152)
		}
		p, err := d.ReadPacket()
		if err != nil || p.PTS != landed || !bytes.Equal(p.Data, all[want].data) || p.Offset != all[want].Offset {
			t.Fatalf("after seeking to %d: packet %+v, %v", pts, p.PTS, err)
		}
	}
	if _, err := seeker.SeekPacket(1, 0); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("stream 1: %v", err)
	}
	if _, err := seeker.SeekPacket(0, -1); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("negative time: %v", err)
	}
	// Reading goes on to the end after a seek.
	if _, err := seeker.SeekPacket(0, 30000); err != nil {
		t.Fatal(err)
	}
	if rest := readAllPackets(t, d); len(rest) != len(all)-30000/1152 {
		t.Errorf("%d packets after the seek, want %d", len(rest), len(all)-30000/1152)
	}
	if _, ok := openDemuxer(t, forwardInput(data)).(media.PacketSeeker); ok {
		t.Error("forward-only input seeks")
	}
}

func TestStreamLength(t *testing.T) {
	counter := func(data []byte, in func([]byte) media.Input) (int64, bool, bool) {
		c, ok := openDemuxer(t, in(data)).(media.StreamLengther)
		if !ok {
			return 0, false, false
		}
		n, known := c.StreamLength(0)
		return n, known, true
	}
	if n, known, ok := counter(untagged(11), randomInput); !ok || !known || n != 11*1152 {
		t.Errorf("untagged: %d, %v, %v", n, known, ok)
	}
	if n, known, ok := counter(encoded(t, 48000, 1, 64, 12345), randomInput); !ok || !known || n != 12345 {
		t.Errorf("tagged: %d, %v, %v", n, known, ok)
	}
	damaged := untagged(11)
	damaged[5*417] = 0x55
	if _, known, ok := counter(damaged, randomInput); !ok || known {
		t.Errorf("damaged file: known %v, ok %v", known, ok)
	}
	if _, _, ok := counter(untagged(11), forwardInput); ok {
		t.Error("a forward-only input counts its frames")
	}
	d := openDemuxer(t, randomInput(untagged(3)))
	c := d.(media.StreamLengther)
	if _, known := c.StreamLength(1); known {
		t.Error("a count for stream 1")
	}
}

func TestProbe(t *testing.T) {
	c := mp3.Container{}
	lame := encoded(t, 44100, 2, 128, 5000)
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"frames", untagged(3), true},
		{"a lone frame has no second header", untagged(1), false},
		{"free format", freeFormat(4), true},
		{"encoded", lame, true},
		{"empty", nil, false},
		{"short", []byte{0xff, 0xfb}, false},
		{"leading tag", append(id3v2("x", 0), untagged(3)...), false},
		{"wave", []byte("RIFF\x24\x00\x00\x00WAVEfmt "), false},
		{"garbage", bytes.Repeat([]byte{0xff, 0xfe}, 100), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Probe(ctx, bytes.NewReader(untagged(3)), 1251); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled probe: %v", err)
	}
	if c.Name() != "mp3" || !slices.Equal(c.Extensions(), []string{".mp3"}) || !c.Accepts("mp3") || c.Accepts("flac") {
		t.Error("name, extensions or Accepts")
	}
}

func TestRegistry(t *testing.T) {
	names := []string{}
	for _, c := range media.Containers() {
		names = append(names, c.Name())
	}
	id3, m := slices.Index(names, "id3"), slices.Index(names, "mp3")
	if id3 < 0 || m < 0 || id3 > m {
		t.Fatalf("containers %v: id3 must be probed before mp3", names)
	}
	if c, ok := media.LookupCodec("mp3"); !ok {
		t.Fatal("codec mp3 is not registered")
	} else if _, ok := c.(media.DecodeCodec); !ok {
		t.Error("codec mp3 cannot decode")
	} else if _, ok := c.(media.EncodeCodec); !ok {
		t.Error("codec mp3 cannot encode")
	}
	maps := media.Mappings("mp3")
	if len(maps) != 1 || maps[0].Codec() != "mp3" {
		t.Fatalf("mappings %v", maps)
	}
	format := floatFormat(44100, 2)
	s, match := maps[0].Identify(media.NativeStream{ID: "mp3", Format: format})
	if match != media.Matched || s.Codec != "mp3" || s.TimeBase != 44100 || s.Frames != media.NoTime || s.Format.Encoding.Bits != 32 {
		t.Fatalf("identify: %+v, %v", s, match)
	}
	if _, match := maps[0].Identify(media.NativeStream{ID: "mp4a", Format: format}); match != media.NoMatch {
		t.Error("identified a foreign stream")
	}
	if _, match := maps[0].Identify(media.NativeStream{ID: "mp3"}); match != media.NoMatch {
		t.Error("identified a stream without a format")
	}
	native, planes, err := maps[0].Describe(s)
	if err != nil || native.ID != "mp3" || planes != nil || !native.Format.Equal(s.Format) {
		t.Fatalf("describe: %+v, %v, %v", native, planes, err)
	}
	if _, _, err := maps[0].Describe(media.Stream{Codec: "flac"}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("describe of another codec: %v", err)
	}
}

func TestOpenByProbe(t *testing.T) {
	// A file opens by content with no hint, and a tag in front is found.
	data := append(id3v2("Found", 0), encoded(t, 44100, 1, 96, 4000)...)
	info, err := media.Probe(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "id3" && info.Container != "mp3" {
		t.Errorf("container %q", info.Container)
	}
	if len(info.Streams) != 1 || info.Streams[0].Frames != 4000 {
		t.Errorf("streams %+v", info.Streams)
	}
	if info.Metadata.Title() != "Found" {
		t.Errorf("title %q", info.Metadata.Title())
	}
}
