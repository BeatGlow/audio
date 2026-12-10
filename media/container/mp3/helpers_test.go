package mp3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
	mp3core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/mp3"
	"github.com/BeatGlow/audio/media/container/mp3"
	"github.com/BeatGlow/audio/tag"
)

// onlyReader hides every capability of its reader but Read.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

// memFile is a seekable in-memory destination.
type memFile struct {
	buf []byte
	pos int64
}

func (m *memFile) Write(p []byte) (int, error) {
	if end := m.pos + int64(len(p)); end > int64(len(m.buf)) {
		m.buf = append(m.buf, make([]byte, end-int64(len(m.buf)))...)
	}
	copy(m.buf[m.pos:], p)
	m.pos += int64(len(p))
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += m.pos
	case io.SeekEnd:
		off += int64(len(m.buf))
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	m.pos = off
	return off, nil
}

// fixture is a named MP3 file.
type fixture struct {
	name string
	data []byte
}

func repoFile(t testing.TB, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// repoFixtures lists the MP3 files of the repository.
func repoFixtures(t testing.TB) []fixture {
	var out []fixture
	for _, rel := range []string{"testdata/mp3-left-44100.mp3", "testdata/mp3-gapless-mono-44100.mp3"} {
		out = append(out, fixture{rel, repoFile(t, rel)})
	}
	return out
}

// isoCases are the ISO conformance streams, which BEATGLOW_MP3_ISO_DIR must
// supply (see scripts/mp3-iso-fixtures.py).
var isoCases = []string{"l3_10101", "l3_10102", "l3_10103", "l3_10105", "l3_10202", "l3_20245", "l3_25208"}

func isoFixtures(t testing.TB) []fixture {
	t.Helper()
	dir := os.Getenv("BEATGLOW_MP3_ISO_DIR")
	if dir == "" {
		t.Skip("set BEATGLOW_MP3_ISO_DIR to the ISO Layer III fixtures")
	}
	var out []fixture
	for _, id := range isoCases {
		data, err := os.ReadFile(filepath.Join(dir, id+".mpg"))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fixture{"iso/" + id, data})
	}
	return out
}

// untagged is count frames of MPEG-1 Layer III, 128 kb/s, 44.1 kHz, mono.
// Empty granules encode silence, so each frame decodes alone.
func untagged(count int) []byte {
	frame := make([]byte, 417)
	copy(frame, "\xff\xfb\x90\xc0")
	return bytes.Repeat(frame, count)
}

// newEncode writes PCM through media.NewWriter.
func newEncode(t testing.TB, w io.Writer, kbps int, f audio.Format, pcm audio.Buffer[float32], o ...media.WriterOption) error {
	t.Helper()
	wr, err := media.NewWriter[float32](t.Context(), w, mp3.Container{}, newCBR(kbps), f, o...)
	if err != nil {
		return err
	}
	if err := writeBatches[float32](wr, pcm, 777); err != nil {
		return errors.Join(err, wr.Abort())
	}
	return wr.Close()
}

func writeBatches[T audio.Sample](w interface {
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

// tone is a deterministic test signal in [-0.6, 0.6].
func tone(channels, frames int, seed float64) audio.Buffer[float32] {
	out := make(audio.Buffer[float32], channels)
	for ch := range out {
		out[ch] = make([]float32, frames)
		for i := range out[ch] {
			t := float64(i)
			v := 0.3*math.Sin(t*(0.031+0.007*float64(ch))+seed) + 0.2*math.Sin(t*0.2123+seed*2) + 0.1*math.Sin(t*0.0007*t/1000)
			out[ch][i] = float32(v)
		}
	}
	return out
}

func floatFormat(rate, channels int) audio.Format {
	layout := audio.StereoLayout
	if channels == 1 {
		layout = audio.MonoLayout
	}
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

// source is the part of a reader the comparisons use.
type source[T audio.Sample] interface {
	audio.Source[T]
	Metadata() tag.Metadata
	TakeMetadataUpdates() []tag.Update
	Close() error
}

func openNew[T audio.Sample](ctx context.Context, r io.Reader, o ...media.ReaderOption) (source[T], error) {
	d, err := media.NewReader[T](ctx, r, o...)
	if err != nil {
		return nil, err
	}
	return d, nil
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
	case errors.Is(err, media.ErrUnsupported), errors.Is(err, media.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, mp3core.ErrCorruptStream):
		return "corrupt"
	}
	return "other"
}

// sameBlocks compares samples bit for bit.
func sameBlocks[T audio.Sample](a, b [][]T) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if len(a[ch]) != len(b[ch]) {
			return false
		}
		for i := range a[ch] {
			if math.Float64bits(float64(a[ch][i])) != math.Float64bits(float64(b[ch][i])) {
				return false
			}
		}
	}
	return true
}

func sameMetadata(t testing.TB, a, b tag.Metadata) bool {
	t.Helper()
	if !reflect.DeepEqual(a.SourceTags(), b.SourceTags()) {
		return false
	}
	pa, pb := a.Artwork(), b.Artwork()
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i].MIMEType != pb[i].MIMEType || pa[i].Role != pb[i].Role ||
			pa[i].Description != pb[i].Description || pa[i].Size != pb[i].Size {
			return false
		}
		if !bytes.Equal(artworkBytes(t, pa[i]), artworkBytes(t, pb[i])) {
			return false
		}
	}
	return true
}

func artworkBytes(t testing.TB, a tag.Artwork) []byte {
	t.Helper()
	r, err := a.Open(t.Context())
	if err != nil {
		return []byte("open error: " + err.Error())
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	if err != nil {
		return []byte("read error: " + err.Error())
	}
	return data
}

func isoDirIfSet() bool { return os.Getenv("BEATGLOW_MP3_ISO_DIR") != "" }

func withFrames(n int64) media.WriterOption { return media.WithFrameCount(n) }

type seekBlocks interface {
	media.Reader[float32]
	audio.FrameSeeker
}

func openNewBlocks(tb testing.TB, r io.Reader) (seekBlocks, error) {
	d, err := media.NewReader[float32](tb.Context(), r)
	if err != nil {
		return nil, err
	}
	s, _ := d.(seekBlocks)
	if s == nil {
		return noSeek{d}, nil
	}
	return s, nil
}

type noSeek struct{ media.Reader[float32] }

func (noSeek) SeekFrame(int64) error { return errors.New("no seeking") }
