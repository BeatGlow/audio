package ogg_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

var surround = map[int]audio.Layout{
	1: audio.MonoLayout, 2: audio.StereoLayout,
	3: {audio.FrontLeft, audio.FrontCenter, audio.FrontRight},
	6: {audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer},
}

func floatFormat(rate, channels int) audio.Format {
	return audio.Format{RateHz: rate, Layout: surround[channels], Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

func floatSignal(channels, frames int) audio.Buffer[float32] {
	planes := goldenSignal(channels, frames)
	out := make(audio.Buffer[float32], channels)
	for ch := range out {
		out[ch] = make([]float32, frames)
		for i, v := range planes[ch] {
			out[ch][i] = float32(float64(v) / (1 << 31))
		}
	}
	return out
}

func intSignal(channels, frames, bits int) audio.Buffer[int32] {
	planes := goldenSignal(channels, frames)
	out := make(audio.Buffer[int32], channels)
	for ch := range out {
		out[ch] = make([]int32, frames)
		for i, v := range planes[ch] {
			out[ch][i] = v >> (32 - bits)
		}
	}
	return out
}

func textMetadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"One", "Two"}},
		{Namespace: "vorbis", Name: "CUSTOM", Values: []string{"x"}, Key: tag.Unknown},
	}, nil)
}

// writeRead writes the PCM with the writer and reads the file back, which
// must hold as many frames as were written.
func writeRead[T audio.Sample](t *testing.T, name string, id media.CodecID, f audio.Format, in audio.Buffer[T], known, meta, seekable bool) {
	t.Helper()
	var nopts []media.WriterOption
	if known {
		nopts = append(nopts, media.WithFrameCount(int64(in.Frames())))
	}
	if meta {
		nopts = append(nopts, media.WithMetadata(textMetadata()))
	}
	var out bytes.Buffer
	var w io.Writer = struct{ io.Writer }{&out}
	var mem memFile
	if seekable {
		w = &mem
	}
	if err := newWrite(t.Context(), w, id, f, in, 777, nopts...); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	file := out.Bytes()
	if seekable {
		file = mem.buf
	}
	r, err := media.NewReader[T](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatalf("%s: reading back: %v", name, err)
	}
	defer func() { _ = r.Close() }()
	// Opus at other rates than 48 kHz rounds short inputs up.
	got := drain[T](t, r, 999)
	if got.Frames() != in.Frames() && (id != ogg.CodecOpus || f.RateHz == 48000 || got.Frames() <= in.Frames()) {
		t.Fatalf("%s: read back %d frames, wrote %d", name, got.Frames(), in.Frames())
	}
}

func TestWriteReadsBack(t *testing.T) {
	files := 0
	counts := []int{0, 1, 100, 959, 960, 1025, 4096, 9001, 30000}
	modes := []struct {
		name                string
		known, meta, seekfl bool
	}{
		{"known", true, false, false},
		{"unknown", false, false, false},
		{"known-meta", true, true, true},
		{"unknown-meta", false, true, true},
	}
	for _, rate := range []int{48000, 24000, 8000} {
		for _, ch := range []int{1, 2, 3, 6} {
			for _, frames := range counts {
				for _, m := range modes {
					if ch > 2 && frames != 1025 && frames != 9001 {
						continue
					}
					name := fmt.Sprintf("opus/%dHz/%dch/%d/%s", rate, ch, frames, m.name)
					writeRead(t, name, ogg.CodecOpus, floatFormat(rate, ch), floatSignal(ch, frames), m.known, m.meta, m.seekfl)
					files++
				}
			}
		}
	}
	for _, rate := range []int{48000, 44100, 8000} {
		for _, ch := range []int{1, 2, 6} {
			for _, frames := range counts {
				for _, m := range modes {
					if ch > 2 && frames != 1025 && frames != 9001 {
						continue
					}
					name := fmt.Sprintf("vorbis/%dHz/%dch/%d/%s", rate, ch, frames, m.name)
					writeRead(t, name, ogg.CodecVorbis, floatFormat(rate, ch), floatSignal(ch, frames), m.known, m.meta, m.seekfl)
					files++
				}
			}
		}
	}
	for _, bits := range []int{8, 16, 24, 32} {
		for _, ch := range []int{1, 2, 6} {
			for _, frames := range counts {
				for _, m := range modes {
					if ch > 2 && frames != 1025 && frames != 9001 || bits != 16 && ch > 2 {
						continue
					}
					f := audio.Format{RateHz: 44100, Layout: layoutOf(ch), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}}
					name := fmt.Sprintf("flac/%dbit/%dch/%d/%s", bits, ch, frames, m.name)
					writeRead(t, name, ogg.CodecFLAC, f, intSignal(ch, frames, bits), m.known, m.meta, m.seekfl)
					files++
				}
			}
		}
	}
	t.Logf("%d written files read back", files)
}

// TestWrittenFilesRead decodes what the writer made with the reader, and
// checks the frame count and tags.
func TestWrittenFilesRead(t *testing.T) {
	for _, frames := range []int{0, 1, 960, 5000, 40000} {
		t.Run(fmt.Sprint(frames), func(t *testing.T) {
			var opus, vorbis, flac bytes.Buffer
			if err := newWrite(t.Context(), &opus, ogg.CodecOpus, floatFormat(48000, 2), floatSignal(2, frames), 4000, media.WithFrameCount(int64(frames)), media.WithMetadata(textMetadata())); err != nil {
				t.Fatal(err)
			}
			if err := newWrite(t.Context(), &vorbis, ogg.CodecVorbis, floatFormat(44100, 2), floatSignal(2, frames), 4000, media.WithMetadata(textMetadata())); err != nil {
				t.Fatal(err)
			}
			f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
			if err := newWrite(t.Context(), &flac, ogg.CodecFLAC, f, intSignal(2, frames, 16), 4000, media.WithMetadata(textMetadata())); err != nil {
				t.Fatal(err)
			}
			checkWritten[float32](t, opus.Bytes(), frames, true)
			checkWritten[int32](t, vorbis.Bytes(), frames, true)
			checkWritten[int32](t, flac.Bytes(), frames, true)
		})
	}
}

func checkWritten[T audio.Sample](t *testing.T, file []byte, frames int, tags bool) {
	t.Helper()
	cur, err := media.NewReader[T](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cur.Close() }()
	got := drain[T](t, cur, 999)
	if got.Frames() != frames {
		t.Errorf("%d frames, want %d", got.Frames(), frames)
	}
	if n, ok := any(cur).(audio.FrameCounter).FrameCount(); !ok || n != int64(frames) {
		t.Errorf("frame count = %d/%v, want %d", n, ok, frames)
	}
	if tags && cur.Metadata().Title() != "A title" {
		t.Errorf("title = %q", cur.Metadata().Title())
	}
}

func TestWriterErrors(t *testing.T) {
	ctx := context.Background()
	codec := lookup(t, ogg.CodecOpus)
	if (ogg.Container{}).Accepts("mp3") || !(ogg.Container{}).Accepts(ogg.CodecOpus) {
		t.Error("Accepts is wrong")
	}
	m, err := ogg.Container{}.NewMuxer(ctx, &bytes.Buffer{}, media.MuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.WritePacket(media.Packet{}); err == nil {
		t.Error("packet before a stream")
	}
	if _, err := m.AddStream(media.Stream{Codec: "mp3"}); err == nil {
		t.Error("unsupported codec accepted")
	}
	enc, err := codec.NewEncoder(ctx, floatFormat(48000, 2), media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	if _, err := m.AddStream(enc.Stream()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddStream(enc.Stream()); err == nil {
		t.Error("second stream accepted")
	}
	if err := m.Abort(); err != nil {
		t.Error(err)
	}
}
