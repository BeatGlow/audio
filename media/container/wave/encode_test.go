package wave_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/wave"
	"github.com/BeatGlow/audio/tag"
)

// input describes the PCM a case writes.
type input struct {
	name   string
	format audio.Format
	frames int
}

func fmtOf(rate int, layout audio.Layout, kind audio.Kind, bits int) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: kind, Bits: bits}}
}

var unpositioned9 = audio.LayoutFromMask(9, 0)

var inputs = []input{
	{"u8 mono odd", fmtOf(8000, audio.MonoLayout, audio.UnsignedPCM, 8), 5},
	{"u8 stereo valid 6", fmtOf(11025, audio.StereoLayout, audio.UnsignedPCM, 6), 301},
	{"s16 mono", fmtOf(16000, audio.MonoLayout, audio.SignedPCM, 16), 1001},
	{"s16 stereo", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 16), 5000},
	{"s16 stereo valid 12", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 12), 2049},
	{"s8 stereo", fmtOf(22050, audio.StereoLayout, audio.SignedPCM, 8), 777},
	{"s24 stereo", fmtOf(96000, audio.StereoLayout, audio.SignedPCM, 24), 3000},
	{"s24 valid 20 stereo", fmtOf(48000, audio.StereoLayout, audio.SignedPCM, 20), 1500},
	{"s32 stereo", fmtOf(192000, audio.StereoLayout, audio.SignedPCM, 32), 2500},
	{"s24 5.1", fmtOf(48000, audio.Surround51Layout, audio.SignedPCM, 24), 1200},
	{"s16 5.1 permuted", fmtOf(48000, audio.Layout{
		audio.FrontCenter, audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer,
	}, audio.SignedPCM, 16), 900},
	{"s16 side surround", fmtOf(48000, audio.Layout{
		audio.SideRight, audio.SideLeft, audio.FrontRight, audio.FrontLeft,
	}, audio.SignedPCM, 16), 333},
	{"s16 unpositioned 9", fmtOf(48000, unpositioned9, audio.SignedPCM, 16), 100},
	{"s16 empty", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 16), 0},
	{"f32 stereo", fmtOf(48000, audio.StereoLayout, audio.FloatPCM, 32), 2000},
	{"f32 5.1", fmtOf(48000, audio.Surround51Layout, audio.FloatPCM, 32), 700},
	{"f64 mono", fmtOf(48000, audio.MonoLayout, audio.FloatPCM, 64), 1500},
	{"f64 stereo", fmtOf(48000, audio.StereoLayout, audio.FloatPCM, 64), 1500},
}

// planes makes deterministic samples within the format's valid bits.
func planes[T audio.Sample](f audio.Format, frames int, seed uint64) audio.Buffer[T] {
	r := rand.New(rand.NewPCG(seed, 7))
	b := make(audio.Buffer[T], len(f.Layout))
	for ch := range b {
		b[ch] = make([]T, frames)
		for i := range b[ch] {
			switch f.Encoding.Kind {
			case audio.FloatPCM:
				b[ch][i] = T(r.Float64()*2 - 1)
			case audio.UnsignedPCM:
				b[ch][i] = T(r.Uint64N(1 << f.Encoding.Bits))
			default:
				half := int64(1) << (f.Encoding.Bits - 1)
				b[ch][i] = T(int64(r.Uint64N(uint64(2*half))) - half)
			}
		}
	}
	return b
}

func testMetadata(t testing.TB) tag.Metadata {
	cover := []byte("\x89PNG not really an image, but bytes")
	art := tag.NewArtwork("image/png", tag.ArtworkFront, "Cover", int64(len(cover)),
		func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(cover)), nil })
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"Wave title"}},
		{Key: tag.Artists, Values: []string{"Wave artist"}},
		{Key: tag.Album, Values: []string{"Wave album"}},
	}, []tag.Artwork{art})
}

func TestWriterRequirements(t *testing.T) {
	in := inputs[3]
	ctx := t.Context()
	codec, _ := media.LookupCodec("pcm-s16le")
	enc := codec.(media.EncodeCodec)
	t.Run("unknown count needs a seekable destination", func(t *testing.T) {
		_, err := media.NewWriter[int32](ctx, &bytes.Buffer{}, wave.Container{}, enc, in.format)
		if !errors.Is(err, media.ErrSeekRequired) {
			t.Fatalf("got %v, want media.ErrSeekRequired", err)
		}
		if !errors.Is(err, media.ErrSeekRequired) {
			t.Fatalf("got %v, want media.ErrSeekRequired", err)
		}
	})
	t.Run("fewer frames than declared", func(t *testing.T) {
		w, err := media.NewWriter[int32](ctx, &bytes.Buffer{}, wave.Container{}, enc, in.format, media.WithFrameCount(10))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteFrames(planes[int32](in.format, 4, 1)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); !errors.Is(err, media.ErrFrameCount) {
			t.Fatalf("Close = %v, want media.ErrFrameCount", err)
		}
	})
	t.Run("more frames than declared", func(t *testing.T) {
		w, err := media.NewWriter[int32](ctx, &bytes.Buffer{}, wave.Container{}, enc, in.format, media.WithFrameCount(3))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteFrames(planes[int32](in.format, 4, 1)); !errors.Is(err, media.ErrFrameCount) {
			t.Fatalf("WriteFrames = %v, want media.ErrFrameCount", err)
		}
		_ = w.Abort()
	})
	t.Run("declared count beyond RIFF is refused", func(t *testing.T) {
		_, err := media.NewWriter[int32](ctx, &bytes.Buffer{}, wave.Container{Signature: wave.RIFF}, enc, in.format, media.WithFrameCount(1<<33))
		if !errors.Is(err, media.ErrFrameCount) {
			t.Fatalf("got %v, want media.ErrFrameCount", err)
		}
	})
	t.Run("accepts", func(t *testing.T) {
		c := wave.Container{ContainerBits: 24}
		for id, want := range map[media.CodecID]bool{
			"pcm-s24le": true, "pcm-s16le": false, "pcm-u8": false, "pcm-f32le": false,
			"alaw": true, "mulaw": true, "flac": false, "pcm-s16be": false,
		} {
			if got := c.Accepts(id); got != want {
				t.Errorf("ContainerBits 24 accepts %s = %v, want %v", id, got, want)
			}
		}
		if !(wave.Container{}).Accepts("pcm-f64le") || (wave.Container{}).Accepts("pcm-s8") {
			t.Error("the zero container must accept pcm-f64le and refuse pcm-s8")
		}
		if _, err := media.NewWriter[int32](ctx, &memFile{}, c, enc, in.format); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("a refused codec gave %v, want media.ErrUnsupported", err)
		}
	})
	t.Run("unknown signature", func(t *testing.T) {
		_, err := media.NewWriter[int32](ctx, &memFile{}, wave.Container{Signature: "XXXX"}, enc, in.format)
		if err == nil {
			t.Fatal("an unknown signature opened")
		}
	})
}

func TestCodecForAcceptsItsOwnChoice(t *testing.T) {
	for _, e := range []audio.Encoding{
		{Kind: audio.UnsignedPCM, Bits: 8}, {Kind: audio.UnsignedPCM, Bits: 5}, {Kind: audio.UnsignedPCM, Bits: 12},
		{Kind: audio.SignedPCM, Bits: 8}, {Kind: audio.SignedPCM, Bits: 16}, {Kind: audio.SignedPCM, Bits: 20},
		{Kind: audio.SignedPCM, Bits: 24}, {Kind: audio.SignedPCM, Bits: 32},
		{Kind: audio.FloatPCM, Bits: 32}, {Kind: audio.FloatPCM, Bits: 64},
	} {
		for _, bits := range []int{0, 8, 16, 24, 32, 64} {
			c := wave.Container{ContainerBits: bits}
			id, err := c.CodecFor(e)
			if err == nil && !c.Accepts(id) {
				t.Errorf("%+v with %d bits: container refuses its own codec %s", e, bits, id)
			}
		}
	}
}

// TestRoundTrip writes a file and reads it back.
func TestRoundTrip(t *testing.T) {
	meta := testMetadata(t)
	for _, in := range inputs {
		if in.frames == 0 {
			continue
		}
		t.Run(in.name, func(t *testing.T) {
			c := wave.Container{}
			id, err := c.CodecFor(in.format.Encoding)
			if err != nil {
				t.Skip(err)
			}
			codec, _ := media.LookupCodec(id)
			var out memFile
			write := func(w interface {
				WriteFrames(audio.Buffer[int32]) (int, error)
				Close() error
			}, data audio.Buffer[int32]) {
				if _, err := w.WriteFrames(data); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if in.format.Encoding.Kind != audio.SignedPCM {
				t.Skip("covered by the golden tests")
			}
			w, err := media.NewWriter[int32](t.Context(), &out, c, codec.(media.EncodeCodec), in.format, media.WithMetadata(meta))
			if err != nil {
				t.Fatal(err)
			}
			data := planes[int32](in.format, in.frames, 5)
			write(w, data)
			r, err := media.NewReader[int32](t.Context(), bytes.NewReader(out.buf))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			// WAVE stores speakers in mask order, so a permuted layout reads
			// back in that order.
			got, end := drain[int32](r, len(in.format.Layout))
			want := make([][]int32, len(data))
			for i, speaker := range r.PCMFormat().Layout {
				want[i] = data[slices.Index(in.format.Layout, speaker)]
			}
			sorted := in.format.Clone()
			sorted.Layout = r.PCMFormat().Layout
			if !r.PCMFormat().Equal(sorted) || !slices.Equal(slices.Sorted(slices.Values(r.PCMFormat().Layout)), slices.Sorted(slices.Values(in.format.Layout))) {
				t.Fatalf("format %+v, wrote %+v", r.PCMFormat(), in.format)
			}
			if !errors.Is(end, io.EOF) || !sameBlocks(got, want) {
				t.Fatalf("read back differs (end %v)", end)
			}
			if r.Metadata().Title() != "Wave title" || len(r.Metadata().Artwork()) != 1 {
				t.Fatalf("metadata %v", r.Metadata().SourceTags())
			}
		})
	}
}
