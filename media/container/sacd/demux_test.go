package sacd_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/sacd"
)

func input(data []byte) media.Input {
	r := bytes.NewReader(data)
	return media.Input{Reader: r, At: r, Size: int64(len(data))}
}

func open(t testing.TB, c sacd.Container, data []byte, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	d, err := c.NewDemuxer(t.Context(), input(data), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func readAll(t testing.TB, d media.Demuxer, stream int) []media.Packet {
	t.Helper()
	var out []media.Packet
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Stream == stream {
			p.Data = slices.Clone(p.Data)
			out = append(out, p)
		}
	}
}

// dsdBytes turns the packets of a stream into DSD bytes, decoding DST
// frames.
func dsdBytes(t testing.TB, s media.Stream, packets []media.Packet) []byte {
	t.Helper()
	var out []byte
	for _, p := range packets {
		switch s.Codec {
		case sacd.CodecDSD:
			out = append(out, p.Data...)
		case sacd.CodecDST:
			f := dsd.SACDFrame{DST: true, Data: p.Data, Missing: len(p.Data) == 0}
			out = append(out, f.DSD(len(s.DSD.Layout))...)
		default:
			t.Fatalf("codec %q", s.Codec)
		}
	}
	return out
}

type disc struct {
	name  string
	image []byte
	areas []areaSpec // Empty for the repository fixture.
}

func discs(t testing.TB) []disc {
	t.Helper()
	missing := map[int]bool{5: true}
	stereoDSD := areaSpec{channels: 2, frames: 9, tracks: [][2]int{{1, 3}, {4, 2}, {6, 3}}, missing: missing}
	stereoDST := areaSpec{channels: 2, dst: true, frames: 9, tracks: [][2]int{{2, 3}, {5, 4}}, missing: map[int]bool{4: true}}
	multi := areaSpec{channels: 5, frames: 6, tracks: [][2]int{{0, 3}, {3, 3}}}
	fixture := fixtureImage(t)
	return []disc{
		{"fixture", fixture, nil},
		{"fixture-plain", plainSectors(fixture), nil},
		{"dsd-2048", buildImage(imageSpec{areas: []areaSpec{stereoDSD}}), []areaSpec{stereoDSD}},
		{"dsd-2064", buildImage(imageSpec{areas: []areaSpec{stereoDSD}, stored: 2064}), []areaSpec{stereoDSD}},
		{"dsd-2054", buildImage(imageSpec{areas: []areaSpec{stereoDSD}, stored: 2054}), []areaSpec{stereoDSD}},
		{"dst", buildImage(imageSpec{areas: []areaSpec{stereoDST}}), []areaSpec{stereoDST}},
		{"dsd-two-areas", buildImage(imageSpec{areas: []areaSpec{stereoDSD, multi}}), []areaSpec{stereoDSD, multi}},
		{"multichannel-only", buildImage(imageSpec{areas: []areaSpec{multi}}), []areaSpec{multi}},
	}
}

// expectedTrack describes what a disc's area presents for a track choice: the
// frames it spans and the DSD bytes of those frames. A negative track
// presents the whole area. It reports false when the choice is invalid.
func expectedTrack(a areaSpec, index, track int) (start, end int, data []byte, ok bool) {
	switch {
	case track < 0:
		start, end = 0, a.frames
	case track == 0:
		if len(a.tracks) == 0 || a.tracks[0][0] == 0 {
			return 0, 0, nil, false
		}
		start, end = 0, a.tracks[0][0]
	case track > len(a.tracks) || a.tracks[track-1][1] == 0:
		return 0, 0, nil, false
	default:
		start, end = a.tracks[track-1][0], a.tracks[track-1][0]+a.tracks[track-1][1]
	}
	data = []byte{}
	for f := start; f < end; f++ {
		frame := dsd.SACDFrame{DST: a.dst, Missing: a.missing[f]}
		if !frame.Missing {
			frame.Data = frameData(a, index, f)
		}
		data = append(data, frame.DSD(a.channels)...)
	}
	return start, end, data, true
}

// Each synthetic disc presents the area and track that was asked for, with
// the layout, track metadata and DSD bytes its table of contents describes.
func TestDemuxerPresentsTheDiscLayout(t *testing.T) {
	for _, dc := range discs(t) {
		if dc.areas == nil {
			continue
		}
		for _, areas := range []struct {
			name  string
			c     sacd.Container
			index int
		}{
			{"preferred", sacd.Container{}, 0},
			{"multichannel", sacd.Container{Areas: sacd.Multichannel}, 1},
		} {
			for _, track := range []int{-1, 0, 1, 2, 3, 4} {
				name := dc.name + "/" + areas.name
				if track >= 0 {
					name += "/track" + string(rune('0'+track))
				}
				t.Run(name, func(t *testing.T) {
					var o media.DemuxOptions
					if track >= 0 {
						o = media.DemuxOptions{Track: track, TrackSelected: true}
					}
					var spec areaSpec
					var data []byte
					var ok bool
					if areas.index < len(dc.areas) {
						spec = dc.areas[areas.index]
						_, _, data, ok = expectedTrack(spec, areas.index, track)
					}
					d, err := areas.c.NewDemuxer(t.Context(), input(dc.image), o)
					if !ok {
						if err == nil {
							_ = d.Close()
							t.Fatal("opened an area or track the disc does not have")
						}
						if track >= 0 && areas.index < len(dc.areas) && !errors.Is(err, audio.ErrInvalidTrack) && !errors.Is(err, media.ErrUnsupported) {
							t.Fatalf("error %v", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = d.Close() }()
					streams := d.Streams()
					if len(streams) != 1 {
						t.Fatalf("%d streams", len(streams))
					}
					s := streams[0]
					samples := int64(len(data)) / int64(spec.channels) * 8
					if s.TimeBase != 2822400 || s.Frames != samples || s.DSD.RateHz != 2822400 || s.DSD.SampleCount != samples || len(s.DSD.Layout) != spec.channels {
						t.Fatalf("stream %+v dsd %+v, want %d samples of %d channels", s, *s.DSD, samples, spec.channels)
					}
					if s.Metadata.TrackCount() != len(spec.tracks) || track > 0 && s.Metadata.TrackNumber() != track {
						t.Fatalf("metadata track %d of %d, want %d of %d", s.Metadata.TrackNumber(), s.Metadata.TrackCount(), track, len(spec.tracks))
					}
					packets := readAll(t, d, 0)
					// The generator's stand-in DST frames are not decodable
					// frames, so only the DSD areas have bytes to compare.
					if got := dsdBytes(t, s, packets); !spec.dst && !bytes.Equal(got, data) || len(got) != len(data) {
						t.Fatalf("%d bytes differ from the %d the disc holds", len(got), len(data))
					}
					for i, p := range packets {
						if p.PTS != int64(i)*37632 || p.Duration != 37632 || !p.Sync || p.End != media.NoTime {
							t.Fatalf("packet %d = %+v", i, p)
						}
					}
					if int64(len(packets))*37632 != s.Frames {
						t.Fatalf("%d packets for %d ticks", len(packets), s.Frames)
					}
				})
			}
		}
	}
}

func TestStreamCodecs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		image []byte
		want  []media.CodecID
		rates []int
	}{
		{"fixture", fixtureImage(t), []media.CodecID{"dst", "dst"}, []int{2, 5}},
		{"dsd", buildImage(imageSpec{areas: []areaSpec{{channels: 2, frames: 3, tracks: [][2]int{{0, 3}}}, {channels: 6, frames: 2, tracks: [][2]int{{0, 2}}}}}),
			[]media.CodecID{"dsd", "dsd"}, []int{2, 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := open(t, sacd.Container{Areas: sacd.Both}, tc.image, media.DemuxOptions{})
			streams := d.Streams()
			if len(streams) != 2 {
				t.Fatalf("%d streams", len(streams))
			}
			for i, s := range streams {
				if s.Codec != tc.want[i] || len(s.DSD.Layout) != tc.rates[i] || len(s.Config) != 0 {
					t.Fatalf("stream %d = %+v", i, s)
				}
			}
			// Both areas arrive interleaved by time, stereo first.
			var last [2]int64
			counts := [2]int{}
			for {
				p, err := d.ReadPacket()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if p.PTS != last[p.Stream] {
					t.Fatalf("stream %d jumps from %d to %d", p.Stream, last[p.Stream], p.PTS)
				}
				last[p.Stream] += 37632
				counts[p.Stream]++
			}
			if int64(counts[0])*37632 != streams[0].Frames || int64(counts[1])*37632 != streams[1].Frames {
				t.Fatalf("packet counts %v for %d and %d ticks", counts, streams[0].Frames, streams[1].Frames)
			}
		})
	}
}

// Seeking lands on the frame at or before the target and reads what a
// sequential read finds there.
func TestSeek(t *testing.T) {
	long := buildImage(imageSpec{areas: []areaSpec{
		{channels: 2, frames: 140, tracks: [][2]int{{3, 60}, {70, 60}}, missing: map[int]bool{50: true, 51: true, 100: true}},
	}})
	longDST := buildImage(imageSpec{areas: []areaSpec{
		{channels: 2, dst: true, frames: 180, tracks: [][2]int{{0, 100}}, missing: map[int]bool{77: true}},
	}, stored: 2064})
	for _, dc := range append(discs(t)[:1:1], disc{"long", long, nil}, disc{"long-dst", longDST, nil}) {
		for _, track := range []int{-1, 1} {
			t.Run(dc.name, func(t *testing.T) {
				var o media.DemuxOptions
				if track > 0 {
					o = media.DemuxOptions{Track: track, TrackSelected: true}
				}
				ref := open(t, sacd.Container{}, dc.image, o)
				all := readAll(t, ref, 0)
				d := open(t, sacd.Container{}, dc.image, o)
				seeker := d.(media.PacketSeeker)
				for _, frame := range []int{0, 1, 2, 5, 17, 50, 51, 52, 77, 99, len(all) - 1, len(all) / 2, 3} {
					if frame < 0 || frame >= len(all) {
						continue
					}
					for _, within := range []int64{0, 5000} {
						pts := int64(frame)*37632 + within
						landed, err := seeker.SeekPacket(0, pts)
						if err != nil {
							t.Fatalf("seek %d: %v", pts, err)
						}
						if landed != int64(frame)*37632 {
							t.Fatalf("seek %d landed at %d", pts, landed)
						}
						got := readAll(t, d, 0)
						if len(got) != len(all)-frame {
							t.Fatalf("after seek to %d: %d packets, want %d", frame, len(got), len(all)-frame)
						}
						for i, p := range got {
							w := all[frame+i]
							if p.PTS != w.PTS || !bytes.Equal(p.Data, w.Data) {
								t.Fatalf("seek to %d: packet %d differs", frame, i)
							}
						}
					}
				}
				// At the end, and past it.
				if landed, err := seeker.SeekPacket(0, int64(len(all))*37632); err != nil || landed != int64(len(all))*37632 {
					t.Fatalf("seek to end = %d, %v", landed, err)
				}
				if p, err := d.ReadPacket(); !errors.Is(err, io.EOF) {
					t.Fatalf("read at end = %v, %v", p, err)
				}
				if _, err := seeker.SeekPacket(0, int64(len(all)+1)*37632); !errors.Is(err, media.ErrUnsupported) {
					t.Fatalf("seek past end = %v", err)
				}
				if _, err := seeker.SeekPacket(0, -1); !errors.Is(err, media.ErrUnsupported) {
					t.Fatalf("seek before start = %v", err)
				}
				if _, err := seeker.SeekPacket(1, 0); !errors.Is(err, media.ErrUnsupported) {
					t.Fatalf("seek in a missing stream = %v", err)
				}
			})
		}
	}
}

func TestDSDSourceSeek(t *testing.T) {
	spec := areaSpec{channels: 2, frames: 40, tracks: [][2]int{{0, 40}}}
	image := buildImage(imageSpec{areas: []areaSpec{spec}})
	_, _, want, _ := expectedTrack(spec, 0, -1)
	src, err := media.NewDSDSource(open(t, sacd.Container{}, image, media.DemuxOptions{}), 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(src)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("read %d bytes, %v; want %d", len(got), err, len(want))
	}
	seeker := src.(io.Seeker)
	for _, off := range []int64{0, 2, 9408 * 3, 9408*17 + 2000, int64(len(want)) - 4} {
		if _, err := seeker.Seek(off, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		rest, err := io.ReadAll(src)
		if err != nil || !bytes.Equal(rest, want[off:]) {
			t.Fatalf("after seek to %d: %d bytes, %v", off, len(rest), err)
		}
	}
}

func TestTrackErrors(t *testing.T) {
	image := buildImage(imageSpec{areas: []areaSpec{{channels: 2, frames: 6, tracks: [][2]int{{0, 3}, {3, 0}}}}})
	for _, track := range []int{0, 2, 3, -1} {
		_, err := sacd.Container{}.NewDemuxer(t.Context(), input(image), media.DemuxOptions{Track: track, TrackSelected: true})
		if !errors.Is(err, audio.ErrInvalidTrack) {
			t.Errorf("track %d: %v", track, err)
		}
	}
}

func TestInputRules(t *testing.T) {
	image := buildImage(imageSpec{areas: []areaSpec{{channels: 2, frames: 6, tracks: [][2]int{{0, 6}}}}})
	c := sacd.Container{}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(image), Size: -1}, media.DemuxOptions{}); !errors.Is(err, media.ErrSeekRequired) {
		t.Errorf("forward-only input: %v", err)
	}
	if _, err := c.NewDemuxer(t.Context(), input([]byte("not a disc")), media.DemuxOptions{}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("not a disc: %v", err)
	}
	//lint:ignore SA1012 a nil context is the case under test
	if _, err := c.NewDemuxer(nil, input(image), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, err := c.NewDemuxer(ctx, input(image), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read: %v", err)
	}
	d = open(t, c, image, media.DemuxOptions{PacketLimit: 2})
	for range 2 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("packet limit: %v", err)
	}
	d = open(t, c, image, media.DemuxOptions{})
	_ = d.Close()
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("closed: %v", err)
	}
}

func TestProbeAndMatch(t *testing.T) {
	c := sacd.Container{}
	for _, dc := range discs(t) {
		ok, err := c.Probe(t.Context(), bytes.NewReader(dc.image), int64(len(dc.image)))
		if err != nil || !ok {
			t.Errorf("%s: probe = %v, %v", dc.name, ok, err)
		}
		// An image at the current position of a seekable input is found by
		// Probe through the reader's view, not by MatchInput.
		r := bytes.NewReader(append([]byte("prefix"), dc.image...))
		_, _ = r.Seek(6, io.SeekStart)
		if c.MatchInput(r) {
			t.Errorf("%s: MatchInput claimed an image", dc.name)
		}
		if info, err := media.Probe(t.Context(), r); err != nil || info.Container != sacd.Name {
			t.Errorf("%s: probe at an offset = %q, %v", dc.name, info.Container, err)
		}
		if pos, _ := r.Seek(0, io.SeekCurrent); pos != 6 {
			t.Errorf("%s: probe moved the input to %d", dc.name, pos)
		}
		if _, err := media.Probe(t.Context(), struct{ io.Reader }{bytes.NewReader(dc.image)}); err == nil {
			t.Errorf("%s: recognized forward-only input", dc.name)
		}
	}
	short := bytes.Repeat([]byte{1}, 3<<20)
	if ok, err := c.Probe(t.Context(), bytes.NewReader(short), int64(len(short))); ok || err != nil {
		t.Errorf("noise: %v, %v", ok, err)
	}
	if c.MatchInput(bytes.NewReader(short)) {
		t.Error("noise matched")
	}
	if c.MatchInput((*sacd.Remote)(nil)) {
		t.Error("nil remote matched")
	}
}

func TestMapping(t *testing.T) {
	for _, id := range []media.CodecID{"dsd", "dst"} {
		var found bool
		for _, m := range media.Mappings(sacd.Name) {
			if m.Codec() == id {
				found = true
				if _, _, err := m.Describe(media.Stream{Codec: id}); !errors.Is(err, media.ErrUnsupported) {
					t.Errorf("describe: %v", err)
				}
			}
		}
		if !found {
			t.Errorf("no mapping for %s", id)
		}
	}
}
