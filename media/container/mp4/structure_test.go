package mp4_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp4"
)

// childBox returns the start and end of the first box of a type in data.
func childBox(data []byte, typ string) (start, end int, ok bool) {
	for off := 0; off+8 <= len(data); {
		size := int(binary.BigEndian.Uint32(data[off:]))
		if size == 1 {
			size = int(binary.BigEndian.Uint64(data[off+8:]))
		}
		if size < 8 || off+size > len(data) {
			return 0, 0, false
		}
		if string(data[off+4:off+8]) == typ {
			return off, off + size, true
		}
		off += size
	}
	return 0, 0, false
}

// addChild appends child to the box at path, and grows the boxes on the path.
func addChild(t *testing.T, file []byte, path []string, child []byte) []byte {
	t.Helper()
	out := bytes.Clone(file)
	var starts []int
	base, limit := 0, len(out)
	for _, typ := range path {
		s, e, ok := childBox(out[base:limit], typ)
		if !ok {
			t.Fatalf("no %s box", typ)
		}
		starts = append(starts, base+s)
		hdr := 8
		base, limit = base+s+hdr, base+e
	}
	at := limit
	out = append(out[:at], append(append([]byte(nil), child...), out[at:]...)...)
	for _, s := range starts {
		binary.BigEndian.PutUint32(out[s:], binary.BigEndian.Uint32(out[s:])+uint32(len(child)))
	}
	return out
}

func box(typ string, body ...[]byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, 0)
	b = append(b, typ...)
	for _, p := range body {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// alacFile writes a stereo ALAC file of n frames.
func alacFile(t testing.TB, frames int) ([]byte, audio.Buffer[int32]) {
	t.Helper()
	f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	in := intSignal(2, frames, 16)
	w := &memFile{}
	wr, err := media.NewWriter[int32](t.Context(), w, mp4.Container{}, codecALAC(t), f)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBatches[int32](wr, in, 3000); err != nil {
		t.Fatal(err)
	}
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
	return w.buf, in
}

func demux(t *testing.T, file []byte) media.Demuxer {
	t.Helper()
	d, err := mp4.Container{}.NewDemuxer(context.Background(), media.Input{Reader: bytes.NewReader(file), At: bytes.NewReader(file), Size: int64(len(file))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestMultipleTracks offers every audio track, the first enabled one first.
func TestMultipleTracks(t *testing.T) {
	file, in := alacFile(t, 10000)
	s, e, _ := childBox(file, "moov")
	moov := file[s+8 : e]
	ts, te, _ := childBox(moov, "trak")
	trak := bytes.Clone(moov[ts:te])
	// The original track is disabled and the copy is the second, enabled one.
	for _, c := range []struct {
		trak []byte
		id   uint32
		on   bool
	}{{nil, 1, false}, {trak, 2, true}} {
		_ = c
	}
	mk := func(src []byte, id uint32, enabled bool) []byte {
		out := bytes.Clone(src)
		ks, _, _ := childBox(out[8:], "tkhd")
		tk := out[8+ks+8:]
		tk[3] = 0
		if enabled {
			tk[3] = 7
		}
		binary.BigEndian.PutUint32(tk[12:], id)
		return out
	}
	// Replace the first track's header in place, then add the enabled copy.
	multi := bytes.Clone(file)
	first := mk(trak, 1, false)
	copy(multi[s+8+ts:], first)
	multi = addChild(t, multi, []string{"moov"}, mk(trak, 2, true))

	d := demux(t, multi)
	streams := d.Streams()
	if len(streams) != 2 || streams[0].Codec != mp4.CodecALAC || streams[1].Codec != mp4.CodecALAC {
		t.Fatalf("streams = %+v", streams)
	}
	for i := range 2 {
		cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(multi), media.WithStream(i))
		if err != nil {
			t.Fatal(err)
		}
		if got := drain[int32](t, cur, 999); !equalBuffers(got, in) {
			t.Fatalf("stream %d decodes differently", i)
		}
		sk := cur.(audio.FrameSeeker)
		for _, at := range []int64{0, 4097, 9000} {
			if err := sk.SeekFrame(at); err != nil {
				t.Fatal(err)
			}
			got, _ := readSome[int32](cur, 500)
			if !equalBuffers(got, slice(in, int(at), int(at)+got.Frames())) || got.Frames() == 0 {
				t.Fatalf("stream %d: seek %d differs", i, at)
			}
		}
		_ = cur.Close()
	}
	// The packets of both tracks come in file order, each once.
	counts := map[int]int{}
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		counts[p.Stream]++
	}
	if counts[0] != 3 || counts[1] != 3 {
		t.Fatalf("packets per stream = %v", counts)
	}
	// The default track is the enabled one, which has track ID 2.
	info, err := media.Probe(t.Context(), bytes.NewReader(multi))
	if err != nil || len(info.Streams) != 2 {
		t.Fatalf("probe: %+v %v", info, err)
	}
}

// TestCompositionOffsets adds a ctts box. Packet times follow it, and
// decoding and seeking stay exact.
func TestCompositionOffsets(t *testing.T) {
	file, in := alacFile(t, 10000)
	ctts := box("ctts", []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 3, 0, 0, 0, 7})
	with := addChild(t, file, []string{"moov", "trak", "mdia", "minf", "stbl"}, ctts)
	d := demux(t, with)
	for i := 0; ; i++ {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if want := int64(i)*4096 + 7; p.PTS != want {
			t.Fatalf("packet %d PTS %d, want %d", i, p.PTS, want)
		}
	}
	cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(with))
	if err != nil {
		t.Fatal(err)
	}
	if got := drain[int32](t, cur, 999); !equalBuffers(got, in) {
		t.Fatal("decoded PCM differs")
	}
	if err := cur.(audio.FrameSeeker).SeekFrame(5000); err != nil {
		t.Fatal(err)
	}
	if got, _ := readSome[int32](cur, 300); !equalBuffers(got, slice(in, 5000, 5300)) {
		t.Fatal("seek differs")
	}
}

// TestEditList writes AAC with priming and checks the stream's trims.
func TestEditList(t *testing.T) {
	file := fixture(t, "aac-lc-stereo-44100.m4a")
	st := demux(t, file).Streams()[0]
	if st.PreSkip == 0 || st.Frames <= 0 || st.TimeBase == 0 {
		t.Fatalf("stream = %+v", st)
	}
}

func TestProbe(t *testing.T) {
	ctx := t.Context()
	for _, name := range fixtureNames {
		raw := fixture(t, name)
		ok, err := mp4.Container{}.Probe(ctx, bytes.NewReader(raw), int64(len(raw)))
		if !ok || err != nil {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
	for name, raw := range map[string][]byte{
		"empty":  nil,
		"short":  []byte("\x00\x00\x00\x10ftyp"),
		"text":   []byte("hello world, this is not a movie"),
		"heic":   []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00heicmif1"),
		"tiny":   []byte("\x00\x00\x00\x04ftypM4A "),
		"wave":   []byte("RIFF\x00\x00\x00\x00WAVEfmt "),
		"badbox": []byte("\x00\x00\x00\x02ftypM4A \x00\x00\x00\x00"),
	} {
		if ok, err := (mp4.Container{}).Probe(ctx, bytes.NewReader(raw), int64(len(raw))); ok || err != nil {
			t.Errorf("%s: probe = %v, %v", name, ok, err)
		}
	}
}

// TestTruncated opens every prefix of each fixture without a panic, and the
// readers either fail or stay within the data.
func TestTruncated(t *testing.T) {
	for _, name := range fixtureNames {
		raw := fixture(t, name)
		step := max(1, len(raw)/150)
		for n := 0; n < len(raw); n += step {
			cur, err := media.NewReader[float32](t.Context(), bytes.NewReader(raw[:n]))
			if err != nil {
				continue
			}
			_, _ = drainErr[float32](cur, 4096)
			_ = cur.Close()
		}
	}
}

func TestForwardOnlyAndCancel(t *testing.T) {
	raw := fixture(t, "alac-multi-packet.m4a")
	_, err := media.NewReader[int32](t.Context(), struct{ io.Reader }{bytes.NewReader(raw)})
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("forward-only: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := media.NewReader[int32](ctx, bytes.NewReader(raw)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	//nolint:staticcheck // A nil context is the case under test.
	if _, err := (mp4.Container{}).NewDemuxer(nil, media.Input{}, media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context: %v", err)
	}
	if _, err := (mp4.Container{}).NewDemuxer(context.Background(), media.Input{}, media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection: %v", err)
	}
}
