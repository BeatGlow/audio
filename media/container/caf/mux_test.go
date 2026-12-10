package caf_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/caf"
)

type rng uint64

func (r *rng) next() uint64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return uint64(*r >> 11)
}

// signal fills planes with a tone and noise that fit the encoding.
func signal[T audio.Sample](f audio.Format, frames int) audio.Buffer[T] {
	r := rng(uint64(frames)*7 + uint64(len(f.Layout)))
	buf := make(audio.Buffer[T], len(f.Layout))
	bits := f.Encoding.Bits
	for ch := range buf {
		buf[ch] = make([]T, frames)
		for i := range buf[ch] {
			wave := math.Sin(float64(i)*0.01*float64(ch+1)) * 0.6
			noise := (float64(r.next()%2000) - 1000) / 40000
			switch p := any(&buf[ch][i]).(type) {
			case *int32:
				span := float64(int64(1) << (bits - 1))
				*p = int32(max(min((wave+noise)*span, span-1), -span))
			case *float32:
				*p = float32(wave + noise)
			case *float64:
				*p = wave + noise
			}
		}
	}
	return buf
}

func writeAll[T audio.Sample](ctx context.Context, w io.Writer, codec media.CodecID, f audio.Format, in audio.Buffer[T],
	o ...media.WriterOption) error {
	found, ok := media.LookupCodec(codec)
	if !ok {
		return fmt.Errorf("codec %s not registered", codec)
	}
	enc, ok := found.(media.EncodeCodec)
	if !ok {
		return fmt.Errorf("codec %s cannot encode", codec)
	}
	wr, err := media.NewWriter[T](ctx, w, caf.Container{}, enc, f, o...)
	if err != nil {
		return err
	}
	for done := 0; done < in.Frames(); {
		end := min(done+777, in.Frames())
		part := make(audio.Buffer[T], len(in))
		for ch := range in {
			part[ch] = in[ch][done:end]
		}
		for part.Frames() > 0 {
			n, err := wr.WriteFrames(part)
			if err != nil {
				return errors.Join(err, wr.Abort())
			}
			for ch := range part {
				part[ch] = part[ch][n:]
			}
		}
		done = end
	}
	return wr.Close()
}

type muxCase struct {
	codec  media.CodecID
	kind   audio.Kind
	bits   int
	layout audio.Layout
	rate   int
	frames int
	lossy  bool
}

func (c muxCase) format() audio.Format {
	return audio.Format{RateHz: c.rate, Layout: c.layout, Encoding: audio.Encoding{Kind: c.kind, Bits: c.bits}}
}

func (c muxCase) name() string {
	return fmt.Sprintf("%s-%dch-%d-%d", c.codec, len(c.layout), c.bits, c.frames)
}

var muxCases = []muxCase{
	{"pcm-s8", audio.SignedPCM, 8, audio.MonoLayout, 8000, 999, false},
	{"pcm-s16le", audio.SignedPCM, 16, audio.StereoLayout, 44100, 10001, false},
	{"pcm-s16be", audio.SignedPCM, 16, audio.MonoLayout, 22050, 5000, false},
	{"pcm-s24le", audio.SignedPCM, 24, audio.StereoLayout, 96000, 3000, false},
	{"pcm-s24be", audio.SignedPCM, 24, audio.Surround51Layout, 48000, 6000, false},
	{"pcm-s24be", audio.SignedPCM, 20, audio.StereoLayout, 48000, 3000, false},
	{"pcm-s32le", audio.SignedPCM, 32, audio.StereoLayout, 44100, 3000, false},
	{"pcm-s32be", audio.SignedPCM, 32, audio.MonoLayout, 44100, 3000, false},
	{"pcm-f32le", audio.FloatPCM, 32, audio.StereoLayout, 44100, 3000, false},
	{"pcm-f32be", audio.FloatPCM, 32, audio.StereoLayout, 44100, 3000, false},
	{"pcm-f64le", audio.FloatPCM, 64, audio.MonoLayout, 44100, 3000, false},
	{"pcm-f64be", audio.FloatPCM, 64, audio.Surround51Layout, 44100, 3000, false},
	{"alaw", audio.SignedPCM, 16, audio.StereoLayout, 8000, 4000, true},
	{"mulaw", audio.SignedPCM, 16, audio.MonoLayout, 8000, 4000, true},
	{"ima4", audio.SignedPCM, 16, audio.StereoLayout, 44100, 5000, true},
	{"alac", audio.SignedPCM, 16, audio.MonoLayout, 44100, 11025, false},
	{"alac", audio.SignedPCM, 16, audio.StereoLayout, 44100, 8192, false},
	{"alac", audio.SignedPCM, 24, audio.StereoLayout, 48000, 9001, false},
	{"alac", audio.SignedPCM, 24, audio.Surround51Layout, 48000, 9600, false},
	{"alac", audio.SignedPCM, 32, audio.StereoLayout, 44100, 5000, false},
	{"alac", audio.SignedPCM, 20, audio.StereoLayout, 44100, 5000, false},
	{"alac", audio.SignedPCM, 16, audio.StereoLayout, 44100, 1, false},
}

// writeCase encodes the case's signal in the form its type needs.
func writeCase(t testing.TB, c muxCase, w io.Writer, o ...media.WriterOption) {
	t.Helper()
	var err error
	switch c.kind {
	case audio.FloatPCM:
		if c.bits == 32 {
			err = writeAll(t.Context(), w, c.codec, c.format(), signal[float32](c.format(), c.frames), o...)
		} else {
			err = writeAll(t.Context(), w, c.codec, c.format(), signal[float64](c.format(), c.frames), o...)
		}
	default:
		err = writeAll(t.Context(), w, c.codec, c.format(), signal[int32](c.format(), c.frames), o...)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func decodeCase(t testing.TB, c muxCase, file []byte) (audio.Format, any) {
	t.Helper()
	switch {
	case c.kind == audio.FloatPCM && c.bits == 32:
		r, err := media.NewReader[float32](t.Context(), bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		return r.PCMFormat(), drainPlanes(t, r, 1000)
	case c.kind == audio.FloatPCM:
		r, err := media.NewReader[float64](t.Context(), bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		return r.PCMFormat(), drainPlanes(t, r, 1000)
	}
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	return r.PCMFormat(), drainPlanes(t, r, 1000)
}

func equalPlanes(a, b any) bool {
	switch x := a.(type) {
	case audio.Buffer[int32]:
		y := b.(audio.Buffer[int32])
		return equal(x, y)
	case audio.Buffer[float32]:
		return equal(x, b.(audio.Buffer[float32]))
	case audio.Buffer[float64]:
		return equal(x, b.(audio.Buffer[float64]))
	}
	return false
}

func equal[T audio.Sample](a, b audio.Buffer[T]) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if a[ch][i] != b[ch][i] {
				return false
			}
		}
	}
	return true
}

// source returns the signal of a case in the type its reader uses.
func source(c muxCase) any {
	switch {
	case c.kind == audio.FloatPCM && c.bits == 32:
		return signal[float32](c.format(), c.frames)
	case c.kind == audio.FloatPCM:
		return signal[float64](c.format(), c.frames)
	}
	return signal[int32](c.format(), c.frames)
}

// chunks lists the chunk types of a file with their sizes.
func chunks(t testing.TB, file []byte) (kinds []string, sizes []int64) {
	t.Helper()
	for pos := 8; pos+12 <= len(file); {
		size := int64(binary.BigEndian.Uint64(file[pos+4:]))
		kinds = append(kinds, string(file[pos:pos+4]))
		sizes = append(sizes, size)
		if size < 0 {
			break
		}
		pos += 12 + int(size)
	}
	return kinds, sizes
}

func TestWriteRoundTrip(t *testing.T) {
	for _, c := range muxCases {
		t.Run(c.name(), func(t *testing.T) {
			var seekable memFile
			writeCase(t, c, &seekable)
			var forward forwardWriter
			writeCase(t, c, &forward)
			var declared forwardWriter
			writeCase(t, c, &declared, media.WithFrameCount(int64(c.frames)))

			format, got := decodeCase(t, c, seekable.buf)
			if format.RateHz != c.rate || len(format.Layout) != len(c.layout) {
				t.Fatalf("format %+v", format)
			}
			if !c.lossy && c.codec != "alac" || c.codec == "alac" {
				if !equalPlanes(got, source(c)) {
					t.Errorf("seekable output does not decode to the input")
				}
			}
			for name, file := range map[string][]byte{"forward": forward.buf.Bytes(), "declared": declared.buf.Bytes()} {
				_, other := decodeCase(t, c, file)
				if !equalPlanes(got, other) {
					t.Errorf("%s output decodes differently from the seekable output", name)
				}
			}

			// The seekable file has no size -1 left. A forward-only PCM file
			// streams its data chunk, or gives its size when declared.
			kinds, sizes := chunks(t, seekable.buf)
			for i, size := range sizes {
				if size < 0 {
					t.Errorf("seekable chunk %s has size %d", kinds[i], size)
				}
			}
			kinds, sizes = chunks(t, forward.buf.Bytes())
			streams := !strings_Contains([]media.CodecID{"alac", "ima4"}, c.codec)
			if streams {
				if kinds[len(kinds)-1] != "data" || sizes[len(sizes)-1] != -1 {
					t.Errorf("forward-only chunks %v sizes %v, want a streamed data chunk", kinds, sizes)
				}
			}
			kinds, sizes = chunks(t, declared.buf.Bytes())
			if sizes[len(sizes)-1] < 0 {
				t.Errorf("declared-length chunks %v sizes %v, want a sized data chunk", kinds, sizes)
			}
		})
	}
}

func strings_Contains(list []media.CodecID, id media.CodecID) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

func TestWriteChunks(t *testing.T) {
	t.Run("alac", func(t *testing.T) {
		c := muxCase{"alac", audio.SignedPCM, 24, audio.Surround51Layout, 48000, 9600, false}
		var f memFile
		writeCase(t, c, &f)
		kinds, _ := chunks(t, f.buf)
		want := []string{"desc", "chan", "kuki", "data", "pakt"}
		if fmt.Sprint(kinds) != fmt.Sprint(want) {
			t.Errorf("chunks %v, want %v", kinds, want)
		}
		var fwd forwardWriter
		writeCase(t, c, &fwd)
		kinds, _ = chunks(t, fwd.buf.Bytes())
		want = []string{"desc", "chan", "kuki", "pakt", "data"}
		if fmt.Sprint(kinds) != fmt.Sprint(want) {
			t.Errorf("forward-only chunks %v, want %v", kinds, want)
		}
	})
	t.Run("pcm", func(t *testing.T) {
		c := muxCase{"pcm-s16le", audio.SignedPCM, 16, audio.StereoLayout, 44100, 100, false}
		var f memFile
		writeCase(t, c, &f)
		kinds, sizes := chunks(t, f.buf)
		if fmt.Sprint(kinds) != "[desc data]" || sizes[1] != 4+400 {
			t.Errorf("chunks %v sizes %v", kinds, sizes)
		}
	})
}

func TestWriteRejects(t *testing.T) {
	var f memFile
	stereo16 := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}}
	if (caf.Container{}).Accepts("pcm-u8") {
		t.Error("pcm-u8 accepted, but CAF has no unsigned form")
	}
	err := writeAll(t.Context(), &f, "pcm-u8", stereo16, signal[int32](stereo16, 10))
	if err == nil {
		t.Error("pcm-u8 written")
	}
	var forward forwardWriter
	c := muxCases[1]
	var err2 error
	func() {
		wr, err := media.NewWriter[int32](t.Context(), &forward, caf.Container{}, mustEncoder(t, c.codec), c.format(),
			media.WithFrameCount(100))
		if err != nil {
			err2 = err
			return
		}
		in := signal[int32](c.format(), 99)
		if _, err := wr.WriteFrames(in); err != nil {
			err2 = err
			return
		}
		err2 = wr.Close()
	}()
	if !errors.Is(err2, media.ErrFrameCount) {
		t.Errorf("short write against a declared count: %v", err2)
	}
}

func mustEncoder(t testing.TB, id media.CodecID) media.EncodeCodec {
	t.Helper()
	found, ok := media.LookupCodec(id)
	if !ok {
		t.Fatalf("codec %s", id)
	}
	return found.(media.EncodeCodec)
}
