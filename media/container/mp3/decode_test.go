package mp3_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Every comparison reads the same bytes from a seekable and a forward-only
// input. The reader must produce the same format, PCM, end and metadata, and
// report a length when the input allows it.

type result[T audio.Sample] struct {
	format audio.Format
	count  int64
	known  bool
	pcm    [][]T
	end    error
}

func inspect[T audio.Sample](src source[T]) result[T] {
	r := result[T]{format: src.PCMFormat()}
	if c, ok := src.(audio.FrameCounter); ok {
		r.count, r.known = c.FrameCount()
	}
	r.pcm, r.end = drain(src, len(r.format.Layout))
	return r
}

type reading struct {
	name string
	wrap func([]byte) io.Reader
}

var readings = []reading{
	{"seekable", func(d []byte) io.Reader { return bytes.NewReader(d) }},
	{"forward", func(d []byte) io.Reader { return onlyReader{bytes.NewReader(d)} }},
}

// compareDecode checks one input in both reading modes.
func compareDecode[T audio.Sample](t *testing.T, data []byte) {
	t.Helper()
	seekable, seekErr := openNew[T](t.Context(), readings[0].wrap(data))
	forward, fwdErr := openNew[T](t.Context(), readings[1].wrap(data))
	if (seekErr == nil) != (fwdErr == nil) {
		t.Fatalf("open: seekable error %v, forward error %v", seekErr, fwdErr)
	}
	if seekErr != nil {
		return
	}
	defer func() { _ = seekable.Close() }()
	defer func() { _ = forward.Close() }()
	sm, fm := seekable.Metadata(), forward.Metadata()
	a, b := inspect(seekable), inspect(forward)
	if !a.format.Equal(b.format) {
		t.Errorf("format: seekable %+v, forward %+v", a.format, b.format)
	}
	if a.known && b.known && a.count != b.count {
		t.Errorf("frame count: seekable %d, forward %d", a.count, b.count)
	}
	if !sameBlocks(a.pcm, b.pcm) {
		t.Errorf("PCM differs: seekable %d frames, forward %d frames", len(a.pcm[0]), len(b.pcm[0]))
	}
	if ea, eb := endClass(a.end), endClass(b.end); ea != eb {
		t.Errorf("end: seekable %v, forward %v", a.end, b.end)
	}
	if !sameMetadata(t, sm, fm) {
		t.Errorf("metadata differs: seekable %v, forward %v", sm.SourceTags(), fm.SourceTags())
	}
	if a.known && a.end != nil && endClass(a.end) == "eof" && a.count != int64(len(a.pcm[0])) {
		t.Errorf("frame count %d, but %d frames decoded", a.count, len(a.pcm[0]))
	}
}

func compareAll(t *testing.T, name string, data []byte) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t.Run("float32", func(t *testing.T) { compareDecode[float32](t, data) })
		t.Run("int32", func(t *testing.T) { compareDecode[int32](t, data) })
	})
}

func TestRepositoryFixturesDecode(t *testing.T) {
	for _, f := range repoFixtures(t) {
		compareAll(t, f.name, f.data)
		r, err := media.NewReader[float32](t.Context(), bytes.NewReader(f.data))
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		_ = r.Close()
	}
}

func TestISOFixturesDecode(t *testing.T) {
	for _, f := range isoFixtures(t) {
		compareAll(t, f.name, f.data)
	}
}

// id3v2 builds a tag with one text frame and padding.
func id3v2(title string, padding int) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	frame = append(frame, make([]byte, padding)...)
	size := len(frame)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, frame...)
}

func ape(size int) []byte {
	b := make([]byte, size)
	write := func(h []byte, flags uint32) {
		copy(h, "APETAGEX")
		binary.LittleEndian.PutUint32(h[8:], 2000)
		binary.LittleEndian.PutUint32(h[12:], uint32(size-32))
		binary.LittleEndian.PutUint32(h[20:], flags)
	}
	write(b, 1<<31|1<<29)
	write(b[len(b)-32:], 1<<31)
	return b
}

func id3v1() []byte {
	b := make([]byte, 128)
	copy(b, "TAG")
	return b
}

func vbri(frames int) []byte {
	input := untagged(1 + frames)
	v := input[36:417]
	copy(v, "VBRI")
	binary.BigEndian.PutUint16(v[4:], 1)
	binary.BigEndian.PutUint32(v[10:], uint32(len(input)))
	binary.BigEndian.PutUint32(v[14:], uint32(frames))
	return input
}

// freeFormat builds frames of 418 or 419 bytes with a zero bitrate index.
func freeFormat(count int) []byte {
	var stream []byte
	for i := range count {
		padding := i % 2
		frame := make([]byte, 418+padding)
		copy(frame, "\xff\xfb\x00\xc0")
		frame[2] |= byte(padding << 1)
		stream = append(stream, frame...)
	}
	return stream
}

// encoded writes a file with the encoder.
func encoded(t testing.TB, rate, channels, kbps, frames int, o ...media.WriterOption) []byte {
	t.Helper()
	var out memFile
	pcm := tone(channels, frames, float64(rate+kbps))
	o = append(slices.Clone(o), withFrames(int64(frames)))
	if err := newEncode(t, &out, kbps, floatFormat(rate, channels), pcm, o...); err != nil {
		t.Fatal(err)
	}
	return out.buf
}

func syntheticFixtures(t testing.TB) []fixture {
	raw := untagged(20)
	lame := encoded(t, 44100, 2, 128, 20000)
	lameMono48 := encoded(t, 48000, 1, 64, 9000)
	return []fixture{
		{"untagged", untagged(8)},
		{"one frame short of probe", untagged(2)},
		{"id3v1 trailer", append(untagged(6), id3v1()...)},
		{"id3v2 trailer", append(untagged(6), id3v2("trailer", 30000)...)},
		{"ape trailer", append(untagged(20), ape(32<<10)...)},
		{"zero padding trailer", append(untagged(20), make([]byte, 32<<10)...)},
		{"resumes after one zero", slices.Concat(raw, make([]byte, 1), raw)},
		{"resumes after four zeros", slices.Concat(raw, make([]byte, 4), raw)},
		{"resumes after long gap", slices.Concat(raw, make([]byte, 32<<10), raw)},
		{"id3v1 in the middle", slices.Concat(raw, id3v1(), raw)},
		{"vbri count", vbri(3)},
		{"free format", freeFormat(5)},
		{"free format long", freeFormat(40)},
		{"lost sync", func() []byte { b := untagged(7); b[3*417] = 0x55; return b }()},
		{"main data exceeds frame", func() []byte { b := untagged(7); b[3*417+6] |= 0x3f; b[3*417+7] |= 0xfc; return b }()},
		{"cut frame", untagged(4)[:4*417-2]},
		{"leading id3v2", append(id3v2("leading", 0), untagged(9)...)},
		{"stacked id3v2", slices.Concat(id3v2("one", 5), id3v2("two", 0), untagged(9))},
		{"id3v2 then zero padding", slices.Concat(id3v2("padded", 0), make([]byte, 700), untagged(9))},
		{"leading id3v2 and trailer", slices.Concat(id3v2("both", 200), untagged(9), id3v1())},
		{"lame stereo", lame},
		{"lame mono 48k", lameMono48},
		{"lame truncated", lame[:len(lame)-1500]},
		{"lame stereo tagged", slices.Concat(id3v2("outer", 40), lame)},
		{"lame with id3v1", append(slices.Clone(lame), id3v1()...)},
		{"mpeg2.5 8k mixed blocks", func() []byte {
			frame := make([]byte, 72)
			copy(frame, "\xff\xe3\x18\xc0")
			frame[4+5], frame[4+6] = 0x01, 0xa0
			return bytes.Repeat(frame, 6)
		}()},
		{"empty", nil},
		{"garbage", bytes.Repeat([]byte{0x12, 0x34}, 3000)},
	}
}

func TestSyntheticFixturesDecode(t *testing.T) {
	for _, f := range syntheticFixtures(t) {
		compareAll(t, f.name, f.data)
	}
}
