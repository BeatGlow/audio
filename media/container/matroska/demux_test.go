package matroska_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/tag"
)

func mono16(number uint64, rate float64) trackDef {
	return trackDef{number: number, uid: number * 10, codec: "A_PCM/INT/LIT", rate: rate, channels: 1, bits: 16}
}

func TestLacing(t *testing.T) {
	f1, f2, f3 := pcm16(10, 1), pcm16(25, 100), pcm16(7, 200)
	frames := [][]byte{f1, f2, f3}
	fixed := [][]byte{pcm16(8, 1), pcm16(8, 2), pcm16(8, 3), pcm16(8, 4)}
	for name, mode := range map[string]byte{"xiph": 2, "ebml": 6} {
		t.Run(name, func(t *testing.T) {
			file := fileDef{
				tracks: []trackDef{mono16(1, 8000)},
				clusters: []clusterDef{{ts: 0, blocks: []blockDef{
					{track: 1, lacing: mode, frames: frames},
					{track: 1, rel: 50, lacing: 4, frames: fixed},
				}}},
			}.bytes()
			for _, d := range []media.Demuxer{open(t, file, media.DemuxOptions{}), openForward(t, file)} {
				pk := packets(t, d)
				if len(pk) != 7 {
					t.Fatalf("%d packets, want 7", len(pk))
				}
				for i, want := range append(slices.Clone(frames), fixed...) {
					if !bytes.Equal(pk[i].Data, want) {
						t.Errorf("packet %d differs", i)
					}
				}
				// Frames of a lace follow each other by their lengths.
				if pk[0].PTS != 0 || pk[1].PTS != 10 || pk[2].PTS != 35 {
					t.Errorf("lace times = %d %d %d", pk[0].PTS, pk[1].PTS, pk[2].PTS)
				}
				if pk[0].Duration != 10 || pk[1].Duration != 25 || pk[3].Duration != 8 {
					t.Errorf("lace durations = %d %d %d", pk[0].Duration, pk[1].Duration, pk[3].Duration)
				}
				// 50 ms at 8 kHz is 400 ticks after the first packet.
				if pk[3].PTS != 400 || pk[4].PTS != 408 {
					t.Errorf("fixed lace times = %d %d", pk[3].PTS, pk[4].PTS)
				}
				_ = d.Close()
			}
		})
	}
}

func TestTrackOrderAndSelection(t *testing.T) {
	a := mono16(1, 8000)
	a.notDefault = true
	b := mono16(2, 16000)
	hidden := mono16(3, 8000)
	hidden.disabled = true
	crypt := mono16(4, 8000)
	crypt.encoded = true
	video := trackDef{number: 5, uid: 50, codec: "V_X", kind: 1}
	unknownCodec := trackDef{number: 6, uid: 60, codec: "A_UNKNOWN", rate: 44100, channels: 2}
	file := fileDef{
		tracks: []trackDef{a, b, hidden, crypt, video, unknownCodec},
		clusters: []clusterDef{{ts: 0, blocks: []blockDef{
			{track: 1, frames: [][]byte{pcm16(8, 0)}},
			{track: 2, frames: [][]byte{pcm16(16, 0)}},
			{track: 3, frames: [][]byte{pcm16(4, 0)}},
			{track: 4, frames: [][]byte{pcm16(4, 0)}},
			{track: 5, frames: [][]byte{pcm16(4, 0)}},
			{track: 6, frames: [][]byte{pcm16(4, 0)}},
		}}},
	}.bytes()
	d := open(t, file, media.DemuxOptions{})
	s := d.Streams()
	if len(s) != 4 {
		t.Fatalf("%d streams, want 4 (the default track, the other track, the encoded one and the unknown codec)", len(s))
	}
	if s[0].Codec != "pcm-s16le" || s[0].Format.RateHz != 16000 || s[0].TimeBase != 16000 ||
		s[3].Codec != "pcm-s16le" || s[3].Format.RateHz != 8000 {
		t.Errorf("decodable streams = %+v %+v", s[0], s[3])
	}
	if s[1].Codec != "" || s[1].NativeID != "A_PCM/INT/LIT" || s[2].Codec != "" || s[2].NativeID != "A_UNKNOWN" {
		t.Errorf("undecodable streams = %+v %+v", s[1], s[2])
	}
	pk := packets(t, d)
	got := map[int]int{}
	for _, p := range pk {
		got[p.Stream]++
	}
	// The encoded track delivers nothing.
	if len(pk) != 3 || got[0] != 1 || got[2] != 1 || got[3] != 1 {
		t.Errorf("packets by stream = %v", got)
	}
	// Both tracks play through the reader.
	for _, c := range []struct{ index, rate int }{{0, 16000}, {3, 8000}} {
		r, err := media.NewReader[int32](context.Background(), bytes.NewReader(file), media.WithStream(c.index))
		if err != nil {
			t.Fatal(err)
		}
		if r.PCMFormat().RateHz != c.rate {
			t.Errorf("stream %d rate = %d", c.index, r.PCMFormat().RateHz)
		}
		if n := drain[int32](t, r, 100).Frames(); n != 8*c.rate/8000 {
			t.Errorf("stream %d decoded %d frames", c.index, n)
		}
	}
	// Without a choice the reader takes the first decodable stream.
	r := newReader[int32](t, file)
	if r.PCMFormat().RateHz != 16000 {
		t.Errorf("default stream rate = %d", r.PCMFormat().RateHz)
	}
}

func TestTimestampScaleAndTrimming(t *testing.T) {
	pad := int64(-250_000) // 0.25 ms at the start of the first block.
	end := int64(500_000)
	file := fileDef{
		scale:  100_000, // Ten units per millisecond.
		tracks: []trackDef{mono16(1, 8000)},
		clusters: []clusterDef{
			{ts: 100, blocks: []blockDef{
				{track: 1, group: true, padding: &pad, frames: [][]byte{pcm16(80, 0)}},
				{track: 1, rel: 100, frames: [][]byte{pcm16(80, 0)}},
				{track: 1, rel: 200, group: true, padding: &end, frames: [][]byte{pcm16(80, 0)}},
			}},
		},
	}.bytes()
	pk := packets(t, open(t, file, media.DemuxOptions{}))
	if len(pk) != 3 {
		t.Fatalf("%d packets", len(pk))
	}
	// Time counts from the first packet: 100 units of 0.1 ms are 10 ms, which
	// is 80 ticks at 8 kHz.
	if pk[0].PTS != 0 || pk[1].PTS != 80 || pk[2].PTS != 160 {
		t.Errorf("times = %d %d %d, want 0 80 160", pk[0].PTS, pk[1].PTS, pk[2].PTS)
	}
	if pk[0].TrimStart != 2 || pk[0].TrimEnd != 0 || pk[2].TrimEnd != 4 || pk[1].TrimStart+pk[1].TrimEnd != 0 {
		t.Errorf("trims = %d/%d %d/%d %d/%d", pk[0].TrimStart, pk[0].TrimEnd, pk[1].TrimStart, pk[1].TrimEnd, pk[2].TrimStart, pk[2].TrimEnd)
	}
	r := newReader[int32](t, file)
	if n := drain[int32](t, r, 64).Frames(); n != 240-2-4 {
		t.Errorf("decoded %d frames, want %d", n, 240-2-4)
	}
}

func TestUnknownSizesAndTruncation(t *testing.T) {
	blocks := func(first uint64) []blockDef {
		return []blockDef{{track: 1, frames: [][]byte{pcm16(100, int(first))}}, {track: 1, rel: 20, frames: [][]byte{pcm16(100, int(first)+100)}}}
	}
	file := fileDef{
		tracks:     []trackDef{mono16(1, 8000)},
		unknownSeg: true,
		clusters: []clusterDef{
			{ts: 0, size: true, blocks: blocks(0)},
			{ts: 1000, size: true, blocks: blocks(200)},
			{ts: 2000, blocks: blocks(400)},
		},
	}.bytes()
	for name, d := range map[string]media.Demuxer{"random": open(t, file, media.DemuxOptions{}), "forward": openForward(t, file)} {
		if pk := packets(t, d); len(pk) != 6 {
			t.Errorf("%s: %d packets, want 6", name, len(pk))
		} else if pk[2].PTS != 8000 || pk[4].PTS != 16000 {
			t.Errorf("%s: cluster times = %d %d", name, pk[2].PTS, pk[4].PTS)
		}
	}
	// A file cut inside a block yields the packets before it, then an error.
	cut := file[:len(file)-50]
	d := open(t, cut, media.DemuxOptions{})
	var n int
	var err error
	for err == nil {
		_, err = d.ReadPacket()
		n++
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) || n != 6 {
		t.Errorf("cut file: %d reads, error %v", n, err)
	}
}

func TestPacketLimit(t *testing.T) {
	file := fileDef{
		tracks:   []trackDef{mono16(1, 8000)},
		clusters: []clusterDef{{blocks: []blockDef{{track: 1, frames: [][]byte{pcm16(8, 0)}}, {track: 1, rel: 1, frames: [][]byte{pcm16(8, 0)}}, {track: 1, rel: 2, frames: [][]byte{pcm16(8, 0)}}}}},
	}.bytes()
	d := open(t, file, media.DemuxOptions{PacketLimit: 2})
	for i := range 2 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("third packet: %v", err)
	}
	r, err := media.NewReader[int32](context.Background(), bytes.NewReader(file), media.WithPacketLimit(2))
	if err == nil {
		_, err = drainErr[int32](r, 4)
	}
	if !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("reader error = %v", err)
	}
}

func TestProbeAndDocType(t *testing.T) {
	plain := fileDef{tracks: []trackDef{mono16(1, 8000)}, clusters: []clusterDef{{blocks: []blockDef{{track: 1, frames: [][]byte{pcm16(8, 0)}}}}}}
	for _, doc := range []string{"matroska", "webm"} {
		plain.docType = doc
		b := plain.bytes()
		ok, err := matroska.Container{}.Probe(context.Background(), bytes.NewReader(b), int64(len(b)))
		if err != nil || !ok {
			t.Errorf("probe %s = %v, %v", doc, ok, err)
		}
		info, err := media.Probe(context.Background(), bytes.NewReader(b))
		if err != nil || info.Container != matroska.Name {
			t.Fatalf("media.Probe = %+v, %v", info, err)
		}
		var got string
		for _, f := range info.Metadata.SourceTags() {
			if f.Namespace == "matroska:ebml" && f.Name == "DocType" {
				got = f.Values[0]
			}
		}
		if got != doc {
			t.Errorf("DocType = %q, want %q", got, doc)
		}
	}
	for name, b := range map[string][]byte{
		"empty":   {},
		"text":    []byte("not a matroska file at all"),
		"doctype": fileDef{docType: "other", tracks: plain.tracks}.bytes(),
		"ebml":    {0x1a, 0x45, 0xdf, 0xa3, 0x80},
	} {
		if ok, err := (matroska.Container{}).Probe(context.Background(), bytes.NewReader(b), int64(len(b))); ok || err != nil {
			t.Errorf("probe %s = %v, %v", name, ok, err)
		}
	}
}

func TestTagsAndAttachments(t *testing.T) {
	simple := func(name, value string) []byte { return el(0x67c8, strEl(0x45a3, name), strEl(0x4487, value)) }
	cover := []byte("\x89PNG cover bytes")
	file := fileDef{
		title:  "Segment title",
		tracks: []trackDef{mono16(1, 8000), mono16(2, 8000)},
		tags: bytes.Join([][]byte{el(0x1254c367,
			el(0x7373, el(0x63c0, uintEl(0x68ca, 50)), simple("TITLE", "The album"), simple("ARTIST", "The album artist")),
			el(0x7373, el(0x63c0, uintEl(0x68ca, 30), uintEl(0x63c5, 10)), simple("TITLE", "Track one"), simple("PART_NUMBER", "4")),
			el(0x7373, el(0x63c0, uintEl(0x68ca, 30), uintEl(0x63c5, 20)), simple("TITLE", "Track two")),
			el(0x7373, el(0x63c0, uintEl(0x68ca, 30), uintEl(0x63c5, 0)), simple("GENRE", "Jazz")),
		)}, nil),
		attach: el(0x1941a469, el(0x61a7, strEl(0x466e, "cover.png"), strEl(0x4660, "image/png"), strEl(0x467e, "Front"), el(0x465c, cover)),
			el(0x61a7, strEl(0x466e, "notes.txt"), strEl(0x4660, "text/plain"), el(0x465c, []byte("text")))),
		afterTags: el(0x1254c367, el(0x7373, el(0x63c0, uintEl(0x68ca, 50)), simple("ALBUM", "Found after the clusters"))),
		clusters:  []clusterDef{{blocks: []blockDef{{track: 1, frames: [][]byte{pcm16(8, 0)}}, {track: 2, rel: 1, frames: [][]byte{pcm16(8, 0)}}}}},
	}.bytes()
	for _, in := range []media.Input{input(file), forwardInput(file)} {
		d, err := matroska.Container{}.NewDemuxer(context.Background(), in, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		random := in.RandomAccess()
		m := d.(media.MetadataSource).Metadata()
		if got := m.Title(); got != "Segment title" {
			t.Errorf("random=%v: title = %q", random, got)
		}
		if got := m.Genres(); len(got) != 1 || got[0] != "Jazz" {
			t.Errorf("random=%v: genres = %v", random, got)
		}
		if got := m.Album(); got != "The album" && (!random || got != "Found after the clusters") {
			t.Errorf("random=%v: album = %q", random, got)
		}
		s := d.Streams()
		if got := s[0].Metadata.Title(); got != "Track one" {
			t.Errorf("random=%v: stream 0 title = %q", random, got)
		}
		if got := s[1].Metadata.Title(); got != "Track two" {
			t.Errorf("random=%v: stream 1 title = %q", random, got)
		}
		if got := s[0].Metadata.TrackNumber(); got != 4 {
			t.Errorf("random=%v: stream 0 track number = %d", random, got)
		}
		art := m.Artwork()
		if random != (len(art) == 1) {
			t.Fatalf("random=%v: %d pictures", random, len(art))
		}
		if random {
			rc, err := art[0].Open(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			if !bytes.Equal(b, cover) || art[0].MIMEType != "image/png" || art[0].Role != 1 {
				t.Errorf("artwork = %q %+v", b, art[0])
			}
		}
		if random {
			if names := tagNames(m); !slices.Contains(names, "ALBUM") {
				t.Errorf("tag after the clusters missing: %v", names)
			}
		}
	}
	none, err := matroska.Container{}.NewDemuxer(context.Background(), input(file), media.DemuxOptions{Metadata: media.MetadataNone})
	if err != nil {
		t.Fatal(err)
	}
	if len(none.(media.MetadataSource).Metadata().SourceTags()) != 0 || len(none.Streams()[0].Metadata.SourceTags()) != 0 {
		t.Error("MetadataNone kept tags")
	}
	text, err := matroska.Container{}.NewDemuxer(context.Background(), input(file), media.DemuxOptions{Metadata: media.MetadataTextOnly})
	if err != nil || len(text.(media.MetadataSource).Metadata().Artwork()) != 0 {
		t.Errorf("MetadataTextOnly kept artwork: %v", err)
	}
}

func tagNames(m tag.Metadata) []string {
	var out []string
	for _, f := range m.SourceTags() {
		out = append(out, f.Name)
	}
	return out
}
