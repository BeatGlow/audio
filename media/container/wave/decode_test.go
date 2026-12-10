package wave_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

type source[T audio.Sample] interface {
	audio.Source[T]
	Metadata() tag.Metadata
	TakeMetadataUpdates() []tag.Update
	Close() error
}

func drain[T audio.Sample](src source[T], channels int) ([][]T, error) {
	out := make([][]T, channels)
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, 777)
	}
	for {
		n, err := src.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err != nil {
			return out, err
		}
	}
}

func endClass(err error) string {
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected eof"
	}
	return "other"
}

func openNew[T audio.Sample](ctx context.Context, r io.Reader) (source[T], error) {
	d, err := media.NewReader[T](ctx, r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func TestRepositoryFixturesOpen(t *testing.T) {
	fixtures := repoFixtures(t)
	if len(fixtures) != 7 {
		t.Fatalf("%d repository fixtures, want 7", len(fixtures))
	}
	for _, f := range fixtures {
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(f.data))
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		_ = r.Close()
	}
}

func TestHandBuiltFilesOpen(t *testing.T) {
	opened := 0
	for _, f := range handFixtures() {
		if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(f.data)); err == nil {
			opened++
		}
	}
	t.Logf("%d hand-built files open", opened)
	if opened < 12 {
		t.Fatalf("only %d hand-built files open", opened)
	}
}

func TestEveryFixtureReadsToItsEnd(t *testing.T) {
	// A guard on the corpus itself: fixtures that should read in full do.
	for _, name := range []string{"s16-stereo-tags", "s24-51-valid20", "rf64", "alaw-stereo", "f32-stereo"} {
		i := slices.IndexFunc(handFixtures(), func(f fixture) bool { return f.name == name })
		f := handFixtures()[i]
		r, err := media.NewReader[float32](t.Context(), bytes.NewReader(f.data))
		if err != nil {
			t.Fatal(name, err)
		}
		_, end := drain[float32](r, len(r.PCMFormat().Layout))
		if !errors.Is(end, io.EOF) {
			t.Errorf("%s ended with %v", name, end)
		}
		_ = r.Close()
	}
}

func TestTruncatedDataKeepsWholeFramesBeforeTheError(t *testing.T) {
	format := chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16))
	cases := []struct {
		name   string
		field  uint32
		frames int
		extra  int // Stray bytes after the last whole frame.
	}{
		{"declared size not reached, short", 4 * 1000, 100, 0},
		{"declared size not reached, long", 4 * 200000, 100000, 0},
		{"unknown size with a partial frame", 0xffffffff, 100000, 2},
	}
	for _, tc := range cases {
		data := riffFile("RIFF", format, tc.field, noise(4*tc.frames+tc.extra, 77), nil)
		if tc.field != 0xffffffff {
			// The RIFF size still names the whole file that was cut.
			copy(data[4:], le32(uint32(4+len(format)+8+int(tc.field))))
		}
		inputs := map[string]io.Reader{
			"random access": bytes.NewReader(data),
			"forward only":  onlyReader{bytes.NewReader(data)},
		}
		for mode, in := range inputs {
			r, err := media.NewReader[int16](t.Context(), in)
			if err != nil {
				t.Fatalf("%s/%s: %v", tc.name, mode, err)
			}
			out, end := drain[int16](r, 2)
			_ = r.Close()
			if len(out[0]) != tc.frames {
				t.Errorf("%s/%s: delivered %d frames, want %d", tc.name, mode, len(out[0]), tc.frames)
			}
			if !errors.Is(end, io.ErrUnexpectedEOF) {
				t.Errorf("%s/%s: ended with %v, want an unexpected EOF", tc.name, mode, end)
			}
		}
	}
}
