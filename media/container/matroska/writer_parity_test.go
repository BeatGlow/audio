package matroska_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/tag"
)

func format(kind audio.Kind, bits, rate int, layout audio.Layout) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: kind, Bits: bits}}
}

// signalFor makes a short tone in the plane type T, with silence at the end.
func signalFor[T audio.Sample](f audio.Format, frames int) audio.Buffer[T] {
	buf := make(audio.Buffer[T], len(f.Layout))
	for ch := range buf {
		buf[ch] = make([]T, frames)
		for i := range buf[ch] {
			if i > frames-frames/8 {
				continue
			}
			v := 0.5*math.Sin(float64(i)*0.03*float64(ch+1)) + 0.2*math.Sin(float64(i)*0.31)
			switch p := any(&buf[ch][i]).(type) {
			case *int32:
				*p = int32(v * float64(int64(1)<<(f.Encoding.Bits-1)) * 0.9)
			case *uint32:
				*p = uint32(128 + int32(v*100))
			case *float32:
				*p = float32(v)
			case *float64:
				*p = v
			}
		}
	}
	return buf
}

func batches[T audio.Sample](w interface {
	WriteFrames(audio.Buffer[T]) (int, error)
}, in audio.Buffer[T], batch int) error {
	for done := 0; done < in.Frames(); {
		end := min(done+batch, in.Frames())
		part := make(audio.Buffer[T], len(in))
		for ch := range in {
			part[ch] = in[ch][done:end]
		}
		for part.Frames() > 0 {
			n, err := w.WriteFrames(part)
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrNoProgress
			}
			for ch := range part {
				part[ch] = part[ch][n:]
			}
		}
		done = end
	}
	return nil
}

type writeCase struct {
	name      string
	container media.MuxContainer
	codec     media.CodecID
	pcm       audio.Format
	batch     int // Frames per write.
}

func pcmBatch(f audio.Format, width int) int { return 32768 / (len(f.Layout) * width) }

func writeCases() []writeCase {
	st, mono := audio.StereoLayout, audio.MonoLayout
	s51 := audio.LayoutFromMask(6, 0x3f)
	mk := matroska.Container{}
	cases := []writeCase{
		{"pcm-u8", mk, "pcm-u8", format(audio.UnsignedPCM, 8, 22050, mono), pcmBatch(format(0, 0, 0, mono), 1)},
		{"pcm-s16le", mk, "pcm-s16le", format(audio.SignedPCM, 16, 44100, st), 8192},
		{"pcm-s16le-mono", mk, "pcm-s16le", format(audio.SignedPCM, 16, 8000, mono), 16384},
		{"pcm-s24le", mk, "pcm-s24le", format(audio.SignedPCM, 24, 48000, st), 5461},
		{"pcm-s24le-51", mk, "pcm-s24le", format(audio.SignedPCM, 24, 48000, s51), 1820},
		{"pcm-s32le", mk, "pcm-s32le", format(audio.SignedPCM, 32, 96000, st), 4096},
		{"pcm-s16be", mk, "pcm-s16be", format(audio.SignedPCM, 16, 44100, st), 8192},
		{"pcm-s24be", mk, "pcm-s24be", format(audio.SignedPCM, 24, 44100, st), 5461},
		{"pcm-s32be", mk, "pcm-s32be", format(audio.SignedPCM, 32, 44100, st), 4096},
		{"pcm-f32le", mk, "pcm-f32le", format(audio.FloatPCM, 32, 48000, st), 4096},
		{"pcm-f64le", mk, "pcm-f64le", format(audio.FloatPCM, 64, 48000, st), 2048},
		{"flac-16", mk, "flac", format(audio.SignedPCM, 16, 44100, st), 777},
		{"flac-24-51", mk, "flac", format(audio.SignedPCM, 24, 48000, s51), 777},
		{"flac-mono", mk, "flac", format(audio.SignedPCM, 16, 22050, mono), 4096},
		{"aac-stereo", mk, "aac", format(audio.FloatPCM, 32, 44100, st), 777},
		{"aac-mono", mk, "aac", format(audio.FloatPCM, 32, 48000, mono), 777},
	}
	for _, rate := range []int{48000, 16000, 8000} {
		f := format(audio.FloatPCM, 32, rate, st)
		cases = append(cases,
			writeCase{fmt.Sprintf("opus-%d", rate), mk, "opus", f, 777},
			writeCase{fmt.Sprintf("webm-opus-%d", rate), matroska.WebM{}, "opus", f, 777})
	}
	cases = append(cases,
		writeCase{"opus-51", mk, "opus", format(audio.FloatPCM, 32, 48000, s51), 777},
		writeCase{"vorbis", mk, "vorbis", format(audio.FloatPCM, 32, 44100, st), 777},
		writeCase{"webm-vorbis", matroska.WebM{}, "vorbis", format(audio.FloatPCM, 32, 48000, st), 777},
		writeCase{"vorbis-mono", mk, "vorbis", format(audio.FloatPCM, 32, 22050, mono), 777})
	return cases
}

// encode writes generated PCM with media.NewWriter and returns the file.
func encode[T audio.Sample](t *testing.T, c writeCase, frames int, known, meta, seekable bool) ([]byte, error) {
	ctx := context.Background()
	in := signalFor[T](c.pcm, frames)
	var nopts []media.WriterOption
	if known {
		nopts = append(nopts, media.WithFrameCount(int64(frames)))
	}
	if meta {
		nopts = append(nopts, media.WithMetadata(testMetadata()))
	}
	found, ok := media.LookupCodec(c.codec)
	if !ok {
		t.Fatalf("codec %s not registered", c.codec)
	}
	var nw io.Writer
	var nf *memFile
	var nb *bytes.Buffer
	if seekable {
		nf = &memFile{}
		nw = nf
	} else {
		nb = &bytes.Buffer{}
		nw = struct{ io.Writer }{nb}
	}
	wr, err := media.NewWriter[T](ctx, nw, c.container, found.(media.EncodeCodec), c.pcm, nopts...)
	if err == nil {
		if err = batches[T](wr, in, c.batch); err != nil {
			err = errors.Join(err, wr.Abort())
		} else {
			err = wr.Close()
		}
	}
	if seekable {
		return nf.buf, err
	}
	return nb.Bytes(), err
}

func testMetadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"One", "Two"}},
		{Key: tag.TrackNumber, Values: []string{"3"}},
	}, nil)
}

// TestWriterReadsBack writes PCM with media.NewWriter and reads the file back.
// Lossless codecs return every frame.
func TestWriterReadsBack(t *testing.T) {
	files := 0
	for _, c := range writeCases() {
		lossless := strings.HasPrefix(c.name, "pcm") || strings.HasPrefix(c.name, "flac")
		for _, frames := range []int{0, 1, 1000, 12345, 70001} {
			if frames == 0 && c.codec == "aac" {
				continue // The AAC codec writes no packet for an empty input.
			}
			for _, mode := range []struct {
				name                  string
				known, meta, seekable bool
			}{
				{"seekable", false, false, true},
				{"known-meta", true, true, true},
				{"forward", false, true, false},
				{"forward-known", true, false, false},
			} {
				t.Run(fmt.Sprintf("%s/%d/%s", c.name, frames, mode.name), func(t *testing.T) {
					var file []byte
					var err error
					switch c.pcm.Encoding.Kind {
					case audio.UnsignedPCM:
						file, err = encode[uint32](t, c, frames, mode.known, mode.meta, mode.seekable)
					case audio.FloatPCM:
						if c.pcm.Encoding.Bits == 64 {
							file, err = encode[float64](t, c, frames, mode.known, mode.meta, mode.seekable)
						} else {
							file, err = encode[float32](t, c, frames, mode.known, mode.meta, mode.seekable)
						}
					default:
						file, err = encode[int32](t, c, frames, mode.known, mode.meta, mode.seekable)
					}
					if err != nil {
						return // The profile refuses this input.
					}
					r, err := media.NewReader[float32](context.Background(), bytes.NewReader(file))
					if err != nil {
						t.Fatalf("reading back: %v", err)
					}
					defer func() { _ = r.Close() }()
					got := 0
					for {
						b, err := r.NextBlock()
						if err == io.EOF {
							break
						}
						if err != nil {
							t.Fatalf("read: %v", err)
						}
						got += b.Frames()
					}
					if lossless && got != frames {
						t.Fatalf("read back %d frames, wrote %d", got, frames)
					}
					files++
				})
			}
		}
	}
	t.Logf("wrote and read back %d files", files)
}
