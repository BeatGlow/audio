package mp4_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	ialac "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/media"
	medaac "github.com/BeatGlow/audio/media/codec/aac"
	medalac "github.com/BeatGlow/audio/media/codec/alac"
	"github.com/BeatGlow/audio/media/container/mp4"
	"github.com/BeatGlow/audio/tag"
)

func testMetadata() tag.Metadata {
	cover := []byte("\x89PNG not really an image")
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "", int64(len(cover)),
		func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(cover)), nil })
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"One", "Two"}},
		{Key: tag.Album, Values: []string{"An album"}},
	}, []tag.Artwork{art})
}

func floatSignal(channels, frames int) audio.Buffer[float32] {
	r := rng(uint64(frames)*7 + uint64(channels))
	buf := make(audio.Buffer[float32], channels)
	for ch := range buf {
		buf[ch] = make([]float32, frames)
		for i := range buf[ch] {
			buf[ch][i] = float32(0.5*math.Sin(float64(i)*0.03*float64(ch+1))) + float32(r.next()%1000)/20000
		}
	}
	return buf
}

func intSignal(channels, frames, bits int) audio.Buffer[int32] {
	r := rng(uint64(frames)*13 + uint64(channels) + uint64(bits))
	span := int64(1) << (bits - 1)
	buf := make(audio.Buffer[int32], channels)
	for ch := range buf {
		buf[ch] = make([]int32, frames)
		for i := range buf[ch] {
			v := int64(float64(span-1)*0.6*math.Sin(float64(i)*0.02*float64(ch+1))) + int64(r.next()%64) - 32
			if i%5000 > 4000 {
				v = 0
			}
			buf[ch][i] = int32(min(max(v, -span), span-1))
		}
	}
	return buf
}

func TestWriteAAC(t *testing.T) {
	ctx := t.Context()
	files := 0
	for _, layout := range []audio.Layout{audio.MonoLayout, audio.StereoLayout, {audio.FrontRight, audio.FrontLeft}} {
		for _, rate := range []int{8000, 22050, 44100, 48000, 96000} {
			f := audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
			for _, frames := range []int{0, 1, 1023, 1024, 1025, 2048, 5000, 30000} {
				for _, meta := range []bool{false, true} {
					in := floatSignal(len(layout), frames)
					var no []media.WriterOption
					if meta {
						no = append(no, media.WithMetadata(testMetadata()))
					}
					if frames%2 == 0 {
						no = append(no, media.WithFrameCount(int64(frames)))
					}
					nw := &memFile{}
					wr, err := media.NewWriter[float32](ctx, nw, mp4.Container{}, medaac.Codec{}, f, no...)
					if err != nil {
						t.Fatal(err)
					}
					if err := writeBatches[float32](wr, in, 777); err != nil {
						t.Fatal(err)
					}
					if err := wr.Close(); err != nil {
						t.Fatal(err)
					}
					files++
					if frames > 0 && rate == 44100 {
						checkWritten(t, nw.buf, frames)
					}
				}
			}
		}
	}
	t.Logf("wrote %d AAC files", files)
}

// checkWritten decodes a written file and checks its frame count.
func checkWritten(t *testing.T, file []byte, frames int) {
	t.Helper()
	cur, err := media.NewReader[float32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	got := drain[float32](t, cur, 1000)
	if got.Frames() != frames {
		t.Fatalf("decoded %d frames, wrote %d", got.Frames(), frames)
	}
	_ = cur.Close()
}

func TestWriteALAC(t *testing.T) {
	ctx := t.Context()
	files := 0
	layouts := []audio.Layout{{audio.FrontCenter}, {audio.FrontRight, audio.FrontLeft}}
	for n := 1; n <= 8; n++ {
		layouts = append(layouts, ialac.PCMLayout(n))
	}
	for _, layout := range layouts {
		for _, bits := range []int{16, 20, 24, 32} {
			f := audio.Format{RateHz: 44100, Layout: layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits}}
			counts := []int{0, 1, 4095, 4096, 4097, 9000}
			if len(layout) > 2 {
				counts = []int{0, 4097}
			}
			for _, frames := range counts {
				for _, meta := range []bool{false, true} {
					in := intSignal(len(layout), frames, bits)
					var no []media.WriterOption
					if meta {
						no = append(no, media.WithMetadata(testMetadata()))
					}
					nw := &memFile{}
					wr, err := media.NewWriter[int32](ctx, nw, mp4.Container{}, codecALAC(t), f, no...)
					if err != nil {
						t.Fatal(err)
					}
					if err := writeBatches[int32](wr, in, 1000); err != nil {
						t.Fatal(err)
					}
					if err := wr.Close(); err != nil {
						t.Fatal(err)
					}
					files++
					if frames > 0 {
						cur, err := media.NewReader[int32](ctx, bytes.NewReader(nw.buf))
						if err != nil {
							t.Fatal(err)
						}
						got := drain[int32](t, cur, 1111)
						if !equalBuffers(got, reorder(in, f.Layout, cur.PCMFormat().Layout)) {
							t.Fatalf("%dch %d-bit %d frames: decoded PCM differs from the input", len(layout), bits, frames)
						}
						if n, ok := any(cur).(audio.FrameCounter).FrameCount(); !ok || n != int64(frames) {
							t.Fatalf("frame count %d/%v, want %d", n, ok, frames)
						}
						_ = cur.Close()
					}
				}
			}
		}
	}
	t.Logf("wrote %d ALAC files", files)
}

func codecALAC(t testing.TB) media.EncodeCodec {
	t.Helper()
	c, ok := media.LookupCodec(medalac.ID)
	if !ok {
		t.Fatal("alac not registered")
	}
	return c.(media.EncodeCodec)
}

func TestWriteErrors(t *testing.T) {
	ctx := t.Context()
	f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	_, err := media.NewWriter[float32](ctx, struct{ io.Writer }{io.Discard}, mp4.Container{}, medaac.Codec{}, f)
	if !errors.Is(err, media.ErrSeekRequired) {
		t.Fatalf("forward-only output: %v", err)
	}
	if (mp4.Container{}).Accepts("opus") || !(mp4.Container{}).Accepts("aac") || !(mp4.Container{}).Accepts("alac") {
		t.Fatal("Accepts")
	}
	// Strict metadata the container cannot store fails.
	m := tag.NewMetadata([]tag.SourceTag{{Key: tag.Unknown, Name: "X", Values: []string{"y"}}}, nil)
	_, nerr := media.NewWriter[float32](ctx, &memFile{}, mp4.Container{}, medaac.Codec{}, f, media.WithMetadata(m), media.WithStrictMetadata())
	if !errors.Is(nerr, media.ErrUnsupportedOption) {
		t.Fatalf("strict metadata: %v", nerr)
	}
}

// reorder puts the planes of in, in layout from, into the order of layout to.
func reorder(in audio.Buffer[int32], from, to audio.Layout) audio.Buffer[int32] {
	out := make(audio.Buffer[int32], len(to))
	for i, c := range to {
		j := slices.Index(from, c)
		if j < 0 {
			j = 0 // Mono as front center.
		}
		out[i] = in[j]
	}
	return out
}
