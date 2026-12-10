package asf_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/asf"
)

func newDemuxer(t testing.TB, data []byte, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	d, err := (asf.Container{}).NewDemuxer(t.Context(), input(data), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// TestStreams checks the stream every fixture describes.
func TestStreams(t *testing.T) {
	tags := map[string]uint16{
		"wma-standard-v1": 0x160, "wma-standard-v2": 0x161, "wma-standard-noise": 0x161,
		"wma-standard-reservoir": 0x161, "wma-standard-variable-asf": 0x161,
		"wma-pro-51-long": 0x162, "wma-pro-low-rate": 0x162,
		"wma-lossless-16-trim": 0x163, "wma-lossless-24-51": 0x163,
		"wma-voice-8k": 0x0a, "wma-voice-16k": 0x0a,
	}
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			d := newDemuxer(t, data, media.DemuxOptions{})
			s := d.Streams()
			if len(s) != 1 || s[0].Codec != "wma" || s[0].Frames != media.NoTime || s[0].PreSkip != 0 {
				t.Fatalf("streams = %+v", s)
			}
			if got := binary.LittleEndian.Uint16(s[0].Config); got != tags[name] {
				t.Fatalf("format tag 0x%04x, want 0x%04x", got, tags[name])
			}
			rate := int(binary.LittleEndian.Uint32(s[0].Config[4:]))
			if s[0].TimeBase != rate || s[0].Format.RateHz != rate || len(s[0].Format.Layout) != int(binary.LittleEndian.Uint16(s[0].Config[2:])) {
				t.Fatalf("stream = %+v", s[0])
			}
			if _, ok := d.(media.MetadataSource); !ok {
				t.Fatal("no metadata source")
			}
		})
	}
}

// TestPackets reads every packet of every fixture and checks the block
// sizes, the first packet's time and that the packets add up.
func TestPackets(t *testing.T) {
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			d := newDemuxer(t, data, media.DemuxOptions{})
			align := int(binary.LittleEndian.Uint16(d.Streams()[0].Config[12:]))
			n := 0
			for {
				p, err := d.ReadPacket()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(p.Data) != align || p.Stream != 0 || p.Duration != media.NoTime || p.End != media.NoTime {
					t.Fatalf("packet %d = %d bytes, stream %d", n, len(p.Data), p.Stream)
				}
				if want := map[bool]int64{true: 0, false: media.NoTime}[n == 0]; p.PTS != want {
					t.Fatalf("packet %d PTS %d", n, p.PTS)
				}
				if p.Sync != (n == 0) || p.Offset <= 0 || p.Offset > int64(len(data)) {
					t.Fatalf("packet %d: sync %v offset %d", n, p.Sync, p.Offset)
				}
				n++
			}
			if n == 0 {
				t.Fatal("no packets")
			}
			if _, err := d.ReadPacket(); err != io.EOF {
				t.Fatalf("read after the end: %v", err)
			}
		})
	}
}

// TestIndex checks the length and the checkpoints the index finds against a
// decode, and that a seek lands where the decoder's output starts.
func TestIndex(t *testing.T) {
	restore := asf.SetSpacing(1)
	defer restore()
	counted, indexed, cold := 0, 0, 0
	for _, name := range fixtureNames(t) {
		data := readFixture(t, name)
		t.Run(name, func(t *testing.T) {
			d := newDemuxer(t, data, media.DemuxOptions{})
			points, ok := asf.Checkpoints(d)
			n, known := d.(media.StreamLengther).StreamLength(0)
			if ok != known {
				t.Fatalf("indexed %v but length known %v", ok, known)
			}
			if !ok {
				return
			}
			indexed++
			src, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = src.Close() }()
			pcm, _ := drain[float32](src, len(src.PCMFormat().Layout), 999)
			if int64(len(pcm[0])) != n {
				t.Fatalf("length %d, decoded %d", n, len(pcm[0]))
			}
			counted++
			if points > 0 {
				cold++
			}
			// Landing never passes the target and moves right with it.
			last := int64(-1)
			for target := int64(0); target <= n; target += 97 {
				landed, err := d.(media.PacketSeeker).SeekPacket(0, target)
				if err != nil {
					t.Fatal(err)
				}
				if landed > target || landed < last {
					t.Fatalf("seek %d landed at %d after %d", target, landed, last)
				}
				last = landed
			}
			if points > 0 && last == 0 {
				t.Fatal("never left the start")
			}
			t.Logf("%d samples, %d checkpoints", n, points)
		})
	}
	t.Logf("%d fixtures indexed, %d with checkpoints", counted, cold)
	if counted != 5 || cold != 4 {
		t.Errorf("want 5 indexed and 4 with checkpoints")
	}
}

func TestSeekErrors(t *testing.T) {
	data := readFixture(t, "wma-standard-v2")
	d := newDemuxer(t, data, media.DemuxOptions{})
	s := d.(media.PacketSeeker)
	if _, err := s.SeekPacket(1, 0); err == nil {
		t.Error("seek in stream 1 succeeded")
	}
	if _, err := s.SeekPacket(0, -1); err == nil {
		t.Error("seek to -1 succeeded")
	}
	if n, ok := d.(media.StreamLengther).StreamLength(1); ok || n != 0 {
		t.Error("length of stream 1")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("read after close: %v", err)
	}
	if _, err := s.SeekPacket(0, 0); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("seek after close: %v", err)
	}
}

func TestOpenErrors(t *testing.T) {
	data := readFixture(t, "wma-standard-v2")
	if _, err := (asf.Container{}).NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{}); !errors.Is(err, media.ErrSeekRequired) {
		t.Errorf("forward-only input: %v", err)
	}
	if _, err := (asf.Container{}).NewDemuxer(t.Context(), input(data), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
	if _, err := (asf.Container{}).NewDemuxer(nil, input(data), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (asf.Container{}).NewDemuxer(ctx, input(data), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: %v", err)
	}
	// A WMA Pro stream with the low bit rate extension opens as a demuxer
	// and fails in the decoder.
	low := readFixture(t, "wma-pro-low-rate")
	if _, err := media.NewReader[float32](t.Context(), bytes.NewReader(low)); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("low-rate Pro: %v", err)
	}
}

func TestPacketLimit(t *testing.T) {
	data := readFixture(t, "wma-standard-v2")
	d := newDemuxer(t, data, media.DemuxOptions{PacketLimit: 2})
	for i := range 2 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("third packet: %v", err)
	}
	r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data), media.WithPacketLimit(2))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := drain[float32](r, 2, 512); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("reader: %v", err)
	}
}

func TestMetadataModes(t *testing.T) {
	data := readFixture(t, "wma-standard-v2")
	all := newDemuxer(t, data, media.DemuxOptions{}).(media.MetadataSource).Metadata()
	text := newDemuxer(t, data, media.DemuxOptions{Metadata: media.MetadataTextOnly}).(media.MetadataSource).Metadata()
	none := newDemuxer(t, data, media.DemuxOptions{Metadata: media.MetadataNone}).(media.MetadataSource).Metadata()
	if len(all.SourceTags()) != 7 || len(text.SourceTags()) != 7 || len(none.SourceTags()) != 0 {
		t.Errorf("tags: all %d, text %d, none %d", len(all.SourceTags()), len(text.SourceTags()), len(none.SourceTags()))
	}
}
