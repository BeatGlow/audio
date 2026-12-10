package ogg_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/flac"
	_ "github.com/BeatGlow/audio/media/codec/opus"
	_ "github.com/BeatGlow/audio/media/codec/vorbis"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

var (
	_ = ogg.Container{}
)

const testdata = "../../../testdata/"

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(testdata + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// memFile is an in-memory io.WriteSeeker.
type memFile struct {
	buf []byte
	pos int64
}

func (f *memFile) Write(p []byte) (int, error) {
	if end := int(f.pos) + len(p); end > len(f.buf) {
		f.buf = append(f.buf, make([]byte, end-len(f.buf))...)
	}
	copy(f.buf[f.pos:], p)
	f.pos += int64(len(p))
	return len(p), nil
}

func (f *memFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += int64(len(f.buf))
	}
	if offset < 0 {
		return 0, errors.New("negative seek")
	}
	f.pos = offset
	return offset, nil
}

func forwardOnly(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} }

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// drain reads a source to its end in chunks.
func drain[T audio.Sample](t testing.TB, src audio.Source[T], chunk int) audio.Buffer[T] {
	t.Helper()
	out, err := drainErr(src, chunk)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return out
}

func drainErr[T audio.Sample](src audio.Source[T], chunk int) (audio.Buffer[T], error) {
	out := make(audio.Buffer[T], len(src.PCMFormat().Layout))
	dst := make(audio.Buffer[T], len(out))
	for ch := range dst {
		dst[ch] = make([]T, chunk)
	}
	for {
		n, err := src.ReadFrames(dst)
		for ch := range out {
			out[ch] = append(out[ch], dst[ch][:n]...)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if n == 0 {
			return out, io.ErrNoProgress
		}
	}
}

func equalBuffers[T audio.Sample](a, b audio.Buffer[T]) bool {
	if len(a) != len(b) {
		return false
	}
	for ch := range a {
		if !slices.Equal(a[ch], b[ch]) {
			return false
		}
	}
	return true
}

func slice[T audio.Sample](b audio.Buffer[T], from, to int) audio.Buffer[T] {
	to = min(to, b.Frames())
	from = min(from, to)
	out := make(audio.Buffer[T], len(b))
	for ch := range b {
		out[ch] = b[ch][from:to]
	}
	return out
}

func readSome[T audio.Sample](src audio.Source[T], n int) (audio.Buffer[T], error) {
	dst := make(audio.Buffer[T], len(src.PCMFormat().Layout))
	for ch := range dst {
		dst[ch] = make([]T, n)
	}
	got, err := src.ReadFrames(dst)
	for ch := range dst {
		dst[ch] = dst[ch][:got]
	}
	return dst, err
}

func sameMetadata(t testing.TB, got, want tag.Metadata) {
	t.Helper()
	if !reflect.DeepEqual(got.SourceTags(), want.SourceTags()) {
		t.Errorf("source tags = %+v, want %+v", got.SourceTags(), want.SourceTags())
	}
	if len(got.Artwork()) != len(want.Artwork()) {
		t.Errorf("%d pictures, want %d", len(got.Artwork()), len(want.Artwork()))
	}
}

// normalizeOgg clears the serial number and checksum of every page, after
// checking the checksums, as the golden tests do. It reports the page
// counts in the golden record's words.
func normalizeOgg(data []byte) ([]byte, string) {
	if !bytes.HasPrefix(data, []byte("OggS")) {
		return data, ""
	}
	out := bytes.Clone(data)
	var serials []uint32
	pages, badCRC := 0, 0
	for page := out; len(page) != 0; pages++ {
		const header = 27
		if len(page) < header || string(page[:4]) != "OggS" || len(page) < header+int(page[26]) {
			return data, "malformed"
		}
		size := header + int(page[26])
		for _, lacing := range page[header:size] {
			size += int(lacing)
		}
		if len(page) < size {
			return data, "malformed"
		}
		serial := binary.LittleEndian.Uint32(page[14:])
		if len(serials) == 0 || serials[len(serials)-1] != serial {
			serials = append(serials, serial)
		}
		stored := binary.LittleEndian.Uint32(page[22:])
		clear(page[22:26])
		if oggCRC(page[:size]) != stored {
			badCRC++
		}
		clear(page[14:18])
		page = page[size:]
	}
	return out, fmt.Sprintf("pages=%d serials=%d bad-crc=%d", pages, len(serials), badCRC)
}

func oggCRC(data []byte) uint32 {
	var crc uint32
	for _, b := range data {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// goldenSignal is the signal of the golden encoder records: full scale signed
// 32-bit planes made with integer arithmetic.
func goldenSignal(channels, frames int) [][]int32 {
	planes := make([][]int32, channels)
	state := uint32(0x5d024ba2)
	for ch := range planes {
		planes[ch] = make([]int32, frames)
	}
	for i := range frames {
		for ch := range planes {
			period := int64(97 + 46*ch)
			phase := int64(i) % period
			wave := phase << 31 / period
			if wave > 1<<30 {
				wave = 1<<31 - wave
			}
			wave -= 1 << 29
			state = state*1664525 + 1013904223
			planes[ch][i] = int32(wave + int64(int32(state)>>8))
		}
	}
	for i, v := range []int32{1<<31 - 1, -1 << 31, 0, -1, 1} {
		if i < frames {
			for ch := range planes {
				planes[ch][i] = v
			}
		}
	}
	return planes
}

func layoutOf(channels int) audio.Layout {
	switch channels {
	case 1:
		return audio.MonoLayout
	case 2:
		return audio.StereoLayout
	}
	return audio.LayoutFromMask(channels, 0)
}

func readGolden(t *testing.T, name string) map[string]string {
	t.Helper()
	data, err := os.ReadFile("../../../internal/test/golden/testdata/golden/" + name)
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, " = "); ok {
			record[key] = value
		}
	}
	return record
}

func lookup(t testing.TB, id media.CodecID) media.EncodeCodec {
	t.Helper()
	c, ok := media.LookupCodec(id)
	if !ok {
		t.Fatalf("codec %s not registered", id)
	}
	return c.(media.EncodeCodec)
}

func newWrite[T audio.Sample](ctx context.Context, w io.Writer, id media.CodecID, f audio.Format, planes audio.Buffer[T], chunk int, o ...media.WriterOption) error {
	c, ok := media.LookupCodec(id)
	if !ok {
		return errors.New("codec missing")
	}
	wr, err := media.NewWriter[T](ctx, w, ogg.Container{}, c.(media.EncodeCodec), f, o...)
	if err != nil {
		return err
	}
	if err := writeChunks(wr, planes, chunk); err != nil {
		return errors.Join(err, wr.Abort())
	}
	return wr.Close()
}

func writeChunks[T audio.Sample](w interface {
	WriteFrames(audio.Buffer[T]) (int, error)
}, in audio.Buffer[T], chunk int) error {
	for done := 0; done < in.Frames(); {
		end := min(done+chunk, in.Frames())
		part := slice(in, done, end)
		for part.Frames() > 0 {
			n, err := w.WriteFrames(part)
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrNoProgress
			}
			part = slice(part, n, part.Frames())
		}
		done = end
	}
	return nil
}
