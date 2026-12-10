package matroska_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// encoded is a stream and its packets from a codec encoder.
type encoded struct {
	stream  media.Stream
	packets []media.Packet
}

func encodeStream[T audio.Sample](t *testing.T, id media.CodecID, f audio.Format, frames int) encoded {
	t.Helper()
	c, ok := media.LookupCodec(id)
	if !ok {
		t.Fatalf("codec %s", id)
	}
	enc, err := c.(media.EncodeCodec).NewEncoder(context.Background(), f, media.EncodeOptions{Frames: int64(frames), FramesKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	var e encoded
	emit := func(p media.Packet) error {
		p.Data = bytes.Clone(p.Data)
		e.packets = append(e.packets, p)
		return nil
	}
	in := signalFor[T](f, frames)
	for off := 0; off < frames; off += 1000 {
		if err := enc.Encode(slice(in, off, off+1000), emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	e.stream = enc.Stream()
	_ = enc.Close()
	return e
}

func timeOf(e encoded, p media.Packet) float64 { return float64(p.PTS) / float64(e.stream.TimeBase) }

// TestMultiTrackWriter writes three streams into one file, in time order, and
// reads each back.
func TestMultiTrackWriter(t *testing.T) {
	st := audio.StereoLayout
	streams := []encoded{
		encodeStream[int32](t, "pcm-s16le", format(audio.SignedPCM, 16, 44100, st), 30000),
		encodeStream[int32](t, "flac", format(audio.SignedPCM, 24, 48000, st), 20000),
		encodeStream[float32](t, "opus", format(audio.FloatPCM, 32, 48000, st), 25000),
	}
	type item struct {
		stream int
		p      media.Packet
	}
	var items []item
	for i, e := range streams {
		for _, p := range e.packets {
			items = append(items, item{i, p})
		}
	}
	slices.SortStableFunc(items, func(a, b item) int {
		x, y := timeOf(streams[a.stream], a.p), timeOf(streams[b.stream], b.p)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	out := &memFile{}
	m, err := matroska.Container{}.NewMuxer(context.Background(), out, media.MuxOptions{Metadata: testMetadata()})
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range streams {
		if idx, err := m.AddStream(e.stream); err != nil || idx != i {
			t.Fatalf("AddStream %d = %d, %v", i, idx, err)
		}
	}
	for _, it := range items {
		p := it.p
		p.Stream = it.stream
		if err := m.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	var final []media.Stream
	for _, e := range streams {
		final = append(final, e.stream)
	}
	if err := m.Finish(final); err != nil {
		t.Fatal(err)
	}

	file := out.buf
	info, err := media.Probe(context.Background(), bytes.NewReader(file))
	if err != nil || len(info.Streams) != 3 {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	for i, want := range []media.CodecID{"pcm-s16le", "flac", "opus"} {
		if info.Streams[i].Codec != want {
			t.Errorf("stream %d codec = %q, want %q", i, info.Streams[i].Codec, want)
		}
	}
	if info.Metadata.Title() != "A title" {
		t.Errorf("title = %q", info.Metadata.Title())
	}
	wantFrames := []int{30000, 20000, 25000}
	for i := range streams {
		r, err := media.NewReader[float32](context.Background(), bytes.NewReader(file), media.WithStream(i))
		if err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
		got := drain[float32](t, r, 777)
		if got.Frames() != wantFrames[i] {
			t.Errorf("stream %d decoded %d frames, want %d", i, got.Frames(), wantFrames[i])
		}
		// The same stream alone gives the same PCM.
		var alone memFile
		sm, _ := matroska.Container{}.NewMuxer(context.Background(), &alone, media.MuxOptions{})
		_, _ = sm.AddStream(streams[i].stream)
		for _, p := range streams[i].packets {
			p.Stream = 0
			if err := sm.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := sm.Finish(nil); err != nil {
			t.Fatal(err)
		}
		want := drain[float32](t, newReader[float32](t, alone.buf), 777)
		if !equalBuffers(got, want) {
			t.Errorf("stream %d differs from the same stream written alone", i)
		}
	}
	// Forward-only reading of the same file gives the same packets in order.
	rand := packets(t, open(t, file, media.DemuxOptions{}))
	fwd := packets(t, openForward(t, file))
	// The PCM stream splits into blocks of at most 8192 samples.
	if len(rand) != len(fwd) || len(rand) < len(items) {
		t.Fatalf("%d and %d packets for %d written", len(rand), len(fwd), len(items))
	}
	for i := range rand {
		if rand[i].Stream != fwd[i].Stream || !bytes.Equal(rand[i].Data, fwd[i].Data) || rand[i].PTS != fwd[i].PTS {
			t.Fatalf("packet %d differs between random and forward reading", i)
		}
	}
}

func TestMuxContainers(t *testing.T) {
	mk, webm := matroska.Container{}, matroska.WebM{}
	for _, id := range []media.CodecID{"pcm-u8", "pcm-s16le", "pcm-s16be", "pcm-s24le", "pcm-s32le", "pcm-f32le", "pcm-f64le",
		"flac", "aac", "opus", "vorbis", "ac3", "eac3", "truehd", "dts", "mp3"} {
		if !mk.Accepts(id) {
			t.Errorf("matroska rejects %s", id)
		}
		if want := id == "opus" || id == "vorbis"; webm.Accepts(id) != want {
			t.Errorf("webm accepts %s = %v", id, !want)
		}
	}
	for _, id := range []media.CodecID{"pcm-s8", "pcm-f32be", "alaw", "unknown", "dsd"} {
		if mk.Accepts(id) || webm.Accepts(id) {
			t.Errorf("accepts %s", id)
		}
	}
	if mk.Name() != "matroska" || webm.Name() != "webm" || !slices.Equal(webm.Extensions(), []string{".webm"}) {
		t.Error("names and extensions")
	}
	// WebM refuses other codecs at AddStream and the reader refuses at open.
	pcm := encodeStream[int32](t, "pcm-s16le", format(audio.SignedPCM, 16, 44100, audio.StereoLayout), 100)
	m, err := webm.NewMuxer(context.Background(), &memFile{}, media.MuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddStream(pcm.stream); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("webm AddStream(pcm) = %v", err)
	}
	pc, _ := media.LookupCodec("pcm-s16le")
	_, err = media.NewWriter[int32](context.Background(), &memFile{}, webm, pc.(media.EncodeCodec), format(audio.SignedPCM, 16, 44100, audio.StereoLayout))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("NewWriter(webm, pcm) = %v", err)
	}
	// A WebM file says so.
	op := encodeStream[float32](t, "opus", format(audio.FloatPCM, 32, 48000, audio.StereoLayout), 4800)
	var out memFile
	wm, _ := webm.NewMuxer(context.Background(), &out, media.MuxOptions{})
	_, _ = wm.AddStream(op.stream)
	for _, p := range op.packets {
		if err := wm.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := wm.Finish(nil); err != nil {
		t.Fatal(err)
	}
	info, err := media.Probe(context.Background(), bytes.NewReader(out.buf))
	if err != nil {
		t.Fatal(err)
	}
	var doc string
	for _, f := range info.Metadata.SourceTags() {
		if f.Name == "DocType" {
			doc = f.Values[0]
		}
	}
	if doc != "webm" || bytes.Contains(out.buf[:64], []byte("matroska")) {
		t.Errorf("DocType = %q", doc)
	}
}

func TestMuxerErrors(t *testing.T) {
	ctx := context.Background()
	pcm := encodeStream[int32](t, "pcm-s16le", format(audio.SignedPCM, 16, 8000, audio.MonoLayout), 100)
	m, _ := matroska.Container{}.NewMuxer(ctx, &memFile{}, media.MuxOptions{})
	if err := m.WritePacket(pcm.packets[0]); err == nil {
		t.Error("packet without a stream")
	}
	if err := m.Finish(nil); err == nil {
		t.Error("Finish without a stream")
	}
	m, _ = matroska.Container{}.NewMuxer(ctx, &memFile{}, media.MuxOptions{})
	_, _ = m.AddStream(pcm.stream)
	bad := pcm.packets[0]
	bad.Data = bad.Data[:3]
	if err := m.WritePacket(bad); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("partial PCM frame = %v", err)
	}
	if err := m.WritePacket(pcm.packets[0]); err != nil {
		t.Fatal(err)
	}
	back := pcm.packets[0]
	back.PTS = -1
	if err := m.WritePacket(back); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("negative time = %v", err)
	}
	if _, err := m.AddStream(pcm.stream); err == nil {
		t.Error("AddStream after the first packet")
	}
	if err := m.Finish(nil); err != nil {
		t.Fatal(err)
	}
	if err := m.WritePacket(pcm.packets[0]); err == nil {
		t.Error("WritePacket after Finish")
	}
	if _, err := (matroska.Container{}).NewMuxer(nil, &memFile{}, media.MuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context = %v", err)
	}
	strict, _ := matroska.Container{}.NewMuxer(ctx, &memFile{}, media.MuxOptions{Strict: true, Metadata: testMetadata()})
	_, _ = strict.AddStream(pcm.stream)
	if err := strict.WritePacket(pcm.packets[0]); err != nil {
		t.Errorf("strict metadata the container stores = %v", err)
	}
}
