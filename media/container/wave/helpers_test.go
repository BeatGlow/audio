package wave_test

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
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

// fixture is a named WAVE file.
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

// repoFixtures lists every WAVE file in the repository.
func repoFixtures(t testing.TB) []fixture {
	var out []fixture
	for _, rel := range []string{
		"testdata/wave-float64-stereo.wav",
		"internal/dts/testdata/xll-51-C.wav",
		"internal/dts/testdata/xll-51-L.wav",
		"internal/dts/testdata/xll-51-LFE.wav",
		"internal/dts/testdata/xll-51-Ls.wav",
		"internal/dts/testdata/xll-51-R.wav",
		"internal/dts/testdata/xll-51-Rs.wav",
	} {
		out = append(out, fixture{rel, repoFile(t, rel)})
	}
	return out
}

func le16(v int) []byte    { return binary.LittleEndian.AppendUint16(nil, uint16(v)) }
func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func le64(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }

func chunk(id string, data []byte) []byte {
	out := append([]byte(id), le32(uint32(len(data)))...)
	out = append(out, data...)
	if len(data)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

// fmtChunk builds a fmt chunk body. A nonzero size of 40 gives
// WAVEFORMATEXTENSIBLE.
func fmtBody(tag, channels, rate, bits, valid int, mask uint32, size int) []byte {
	frame := channels * bits / 8
	b := append([]byte{}, le16(tag)...)
	b = append(b, le16(channels)...)
	b = append(b, le32(uint32(rate))...)
	b = append(b, le32(uint32(rate*frame))...)
	b = append(b, le16(frame)...)
	b = append(b, le16(bits)...)
	switch size {
	case 16:
		return b
	case 18:
		return append(b, 0, 0)
	}
	binary.LittleEndian.PutUint16(b, 0xfffe)
	b = append(b, le16(22)...)
	b = append(b, le16(valid)...)
	b = append(b, le32(mask)...)
	b = append(b, le16(tag)...)
	return append(b, "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"...)
}

// riffFile assembles a file. sizes of zero use the real lengths.
func riffFile(sig string, head []byte, dataField uint32, data []byte, tail []byte) []byte {
	body := append([]byte("WAVE"), head...)
	body = append(body, "data"...)
	body = append(body, le32(dataField)...)
	body = append(body, data...)
	if len(data)%2 != 0 {
		body = append(body, 0)
	}
	body = append(body, tail...)
	return append(append([]byte(sig), le32(uint32(len(body)))...), body...)
}

// rf64File builds an RF64 or BW64 file with a ds64 chunk that carries the
// real sizes and 0xFFFFFFFF in the 32-bit fields.
func rf64File(sig string, head []byte, data []byte, frames uint64) []byte {
	ds64 := func(riff uint64) []byte {
		return chunk("ds64", append(append(append(le64(riff), le64(uint64(len(data)))...), le64(frames)...), le32(0)...))
	}
	build := func(riff uint64) []byte {
		body := append([]byte("WAVE"), ds64(riff)...)
		body = append(body, head...)
		body = append(body, "data"...)
		body = append(body, le32(0xffffffff)...)
		body = append(body, data...)
		if len(data)%2 != 0 {
			body = append(body, 0)
		}
		return append(append([]byte(sig), le32(0xffffffff)...), body...)
	}
	return build(uint64(len(build(0)) - 8))
}

func noise(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func floatNoise32(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 1))
	b := make([]byte, 0, 4*n)
	for range n {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(r.Float64()*2-1)))
	}
	return b
}

func floatNoise64(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 2))
	b := make([]byte, 0, 8*n)
	for range n {
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(r.Float64()*2-1))
	}
	return b
}

var infoList = chunk("LIST", append([]byte("INFO"),
	append(chunk("INAM", []byte("Hand title\x00")), chunk("IART", []byte("Hand artist\x00"))...)...))

// id3Chunk is a minimal ID3v2.4 tag in an "ID3 " chunk.
func id3Chunk(title string) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	size := len(frame)
	tagBytes := append([]byte("ID3\x04\x00\x00"), byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return chunk("ID3 ", append(tagBytes, frame...))
}

// handFixtures are files built byte by byte to reach corners of the header.
func handFixtures() []fixture {
	s16 := noise(4*3000, 1)
	ex51 := fmtBody(1, 6, 48000, 24, 20, 0x60f, 40)
	fixtures := []fixture{
		{"u8-mono-odd", riffFile("RIFF", chunk("fmt ", fmtBody(1, 1, 8000, 8, 8, 0, 16)), 101, noise(101, 2), nil)},
		{"u8-valid7", riffFile("RIFF", chunk("fmt ", fmtBody(1, 1, 8000, 8, 7, 0, 40)), 64, noise(64, 3), nil)},
		{"s16-stereo-tags", riffFile("RIFF",
			append(infoList, chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16))...), uint32(len(s16)), s16,
			append(chunk("junk", []byte{1, 2, 3}), id3Chunk("After audio")...))},
		{"s16-stereo-id3-before", riffFile("RIFF",
			append(chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), id3Chunk("Before audio")...), uint32(len(s16)), s16, nil)},
		{"s16-extensible-mask-zero", riffFile("RIFF", chunk("fmt ", fmtBody(1, 3, 44100, 16, 16, 0, 40)), uint32(6*1000), noise(6*1000, 4), nil)},
		{"s24-51-valid20", riffFile("RIFF", chunk("fmt ", ex51), 18*500, noise(18*500, 5), nil)},
		{"s24-mono", riffFile("RIFF", chunk("fmt ", fmtBody(1, 1, 96000, 24, 24, 0, 16)), 3*9000, noise(3*9000, 6), nil)},
		{"s32-valid24", riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 48000, 32, 24, 0x3, 40)), 8*2000, noise(8*2000, 7), nil)},
		{"f32-stereo", riffFile("RIFF", chunk("fmt ", fmtBody(3, 2, 48000, 32, 32, 0, 18)), 8*3000, floatNoise32(6000, 8), nil)},
		{"f64-mono", riffFile("RIFF", chunk("fmt ", fmtBody(3, 1, 48000, 64, 64, 0, 18)), 8*3000, floatNoise64(3000, 9), nil)},
		{"alaw-stereo", riffFile("RIFF", append(chunk("fmt ", fmtBody(6, 2, 8000, 8, 8, 0, 18)), chunk("fact", le32(5000))...), 10000, noise(10000, 10), nil)},
		{"mulaw-mono", riffFile("RIFF", append(chunk("fmt ", fmtBody(7, 1, 8000, 8, 8, 0, 18)), chunk("fact", le32(7000))...), 7000, noise(7000, 11), nil)},
		{"rf64", rf64File("RF64", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), s16, uint64(len(s16)/4))},
		{"bw64", rf64File("BW64", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0x3, 40)), s16, 0)},
		{"rf64-51-s24", rf64File("RF64", chunk("fmt ", ex51), noise(18*400, 15), 400)},
		{"unknown-size-zero", riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), 0, nil, nil)},
		{"truncated-header", riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), 12000, noise(5000, 12), nil)},
		{"odd-data-size", riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), 1001, noise(1001, 13), nil)},
		{"unsupported-tag", riffFile("RIFF", chunk("fmt ", fmtBody(0x55, 2, 44100, 16, 16, 0, 16)), 400, noise(400, 14), nil)},
		{"no-data", append([]byte("RIFF\x04\x00\x00\x00WAVE"), nil...)},
		{"not-wave", []byte("RIFF\x04\x00\x00\x00AVI ")},
	}
	// Files of several packets, with tags on both sides of the audio.
	long16 := noise(4*100001, 31)
	fixtures = append(fixtures,
		fixture{"long-s16-stereo", riffFile("RIFF", append(infoList, chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16))...),
			uint32(len(long16)), long16, id3Chunk("Long"))},
		fixture{"long-s24-51-valid20", riffFile("RIFF", chunk("fmt ", ex51), 18*6001, noise(18*6001, 32), nil)},
		fixture{"long-f32-mono", riffFile("RIFF", chunk("fmt ", fmtBody(3, 1, 48000, 32, 32, 0, 18)), 4*30001, floatNoise32(30001, 33), nil)},
		fixture{"long-u8-stereo", riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 8000, 8, 8, 0, 16)), 2*70001, noise(2*70001, 34), nil)},
		fixture{"long-alaw-mono", riffFile("RIFF", append(chunk("fmt ", fmtBody(6, 1, 8000, 8, 8, 0, 18)), chunk("fact", le32(90001))...), 90001, noise(90001, 35), nil)},
		fixture{"long-rf64-s32", rf64File("RF64", chunk("fmt ", fmtBody(1, 2, 48000, 32, 32, 0, 16)), noise(8*20001, 36), 20001)},
		fixture{"long-f64-stereo", riffFile("RIFF", chunk("fmt ", fmtBody(3, 2, 48000, 64, 64, 0x3, 40)), 16*9001, floatNoise64(2*9001, 37), nil)},
		fixture{"long-truncated-s16", func() []byte {
			full := riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), uint32(len(long16)), long16, nil)
			return full[:len(full)-3001]
		}()},
		fixture{"truncated-mid-frame", func() []byte {
			full := riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), 4000, noise(4000, 38), nil)
			return full[:len(full)-1999]
		}()},
	)
	// A file where the data chunk is cut at an odd size and has no pad.
	cut := riffFile("RIFF", chunk("fmt ", fmtBody(1, 2, 44100, 16, 16, 0, 16)), 0xffffffff, s16[:len(s16)-2], nil)
	fixtures = append(fixtures, fixture{"streamed-partial-frame", cut})
	return fixtures
}

// Samples have no NaN, so values compare
// with ==.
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

var _ media.Container
