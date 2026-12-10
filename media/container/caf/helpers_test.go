package caf_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/alac"
	_ "github.com/BeatGlow/audio/media/codec/g711"
	_ "github.com/BeatGlow/audio/media/codec/ima4"
	_ "github.com/BeatGlow/audio/media/codec/pcm"
	_ "github.com/BeatGlow/audio/media/container/caf"
)

// fixtureDir is the shared fixture directory.
const fixtureDir = "../../../testdata"

// fixture describes one reference file and what the reference decoders
// make of it. Hash is the SHA-256 of the interleaved PCM in Pack form.
type fixture struct {
	file     string
	codec    media.CodecID
	pack     string // The sample form of the hash: s8, s16le, s24le, s32le, f32le or f64le.
	channels int
	rate     int
	frames   int
	hash     string
}

// Expected PCM comes from the reference decoders. For files from ffmpeg it
// is ffmpeg's decode, checked against afconvert's. The two mono ALAC files
// are the exception: ffmpeg 9.0.2 trims the remainder frames from a last
// packet that is already short, so their expected PCM is afconvert's decode,
// which equals the source signal.
//
// The IMA4 file is the exception to the exception. Its hash is this
// repository's decode, which equals the decode of the same payload in
// AIFF-C. afconvert's decode differs from the second 64-frame block on, by up
// to 127 steps, so the ima4 codec is not bit exact with Core Audio. The test
// covers the container only.
var fixtures = []fixture{
	{"caf-alac16-mono-ffmpeg.caf", "alac", "s16le", 1, 44100, 11025, "e9158bc073c994a4ff6ea3d77eb0232a9c58621f34879f2928a9607bc5aed867"},
	{"caf-alac16-stereo-ffmpeg.caf", "alac", "s16le", 2, 44100, 13230, "8b867a9802f9c44f7be010b60e988dc45287fdd7b6500ef6cd05e5f1964ff4c9"},
	{"caf-alac24-stereo-ffmpeg.caf", "alac", "s24le", 2, 44100, 13230, "5810cdcc7ae55cba676689829b95106414d1ba4be4f2e033c0a5ad798ecffd15"},
	{"caf-alac24-51-ffmpeg.caf", "alac", "s24le", 6, 48000, 9600, "cc38202c8420c7f93281c5ef1fb19fb6517426e957e81473b6fd61013570f9b3"},
	{"caf-s16le-stereo.caf", "pcm-s16le", "s16le", 2, 44100, 13230, "8b867a9802f9c44f7be010b60e988dc45287fdd7b6500ef6cd05e5f1964ff4c9"},
	{"caf-s16be-mono.caf", "pcm-s16be", "s16le", 1, 44100, 11025, "e9158bc073c994a4ff6ea3d77eb0232a9c58621f34879f2928a9607bc5aed867"},
	{"caf-s24be-51.caf", "pcm-s24be", "s24le", 6, 48000, 9600, "cc38202c8420c7f93281c5ef1fb19fb6517426e957e81473b6fd61013570f9b3"},
	{"caf-s32le-stereo.caf", "pcm-s32le", "s32le", 2, 44100, 13230, "f1b74c67f4dc376cf6a83cd2ef4629d5410659afd39c75dee2174470c1a30eff"},
	{"caf-f32le-stereo.caf", "pcm-f32le", "f32le", 2, 44100, 13230, "2ae7911e0c96a4979b0488e1f2f4dafba35557d98feacd976ef6b121fae5d816"},
	{"caf-f64be-mono.caf", "pcm-f64be", "f64le", 1, 44100, 11025, "8dc395031cabc36a381f7665f471c1c414d77481217039327cfd688fdfd0f618"},
	{"caf-s8-mono.caf", "pcm-s8", "s8", 1, 44100, 11025, "692bff0163e085dd6bba15b4d3a8b5bc8451203d4aaba737c07e4c04c3aa897e"},
	{"caf-alaw-mono.caf", "alaw", "s16le", 1, 44100, 11025, "5d1f0509106c44b96495711a9f402916f2f3b5807db1954bf53b14d68dd10e07"},
	{"caf-mulaw-stereo.caf", "mulaw", "s16le", 2, 44100, 13230, "36534b21a3b8a703595151b8ee8179a0246b126c554a7090f7a0fefc0003264d"},
	{"caf-alac24-stereo-afconvert.caf", "alac", "s24le", 2, 44100, 13230, "5810cdcc7ae55cba676689829b95106414d1ba4be4f2e033c0a5ad798ecffd15"},
	{"caf-alac24-51-afconvert.caf", "alac", "s24le", 6, 48000, 9600, "cc38202c8420c7f93281c5ef1fb19fb6517426e957e81473b6fd61013570f9b3"},
	{"caf-alac16-mono-afconvert.caf", "alac", "s16le", 1, 44100, 11025, "e9158bc073c994a4ff6ea3d77eb0232a9c58621f34879f2928a9607bc5aed867"},
	{"caf-s24le-stereo-afconvert.caf", "pcm-s24le", "s24le", 2, 44100, 13230, "5810cdcc7ae55cba676689829b95106414d1ba4be4f2e033c0a5ad798ecffd15"},
	{"caf-f32be-stereo-afconvert.caf", "pcm-f32be", "f32le", 2, 44100, 13230, "519b2a91cd96f9366cc5eb41c307efa85c8d80cd9aa3780eb4477bb5a337534e"},
	{"caf-ima4-mono-afconvert.caf", "ima4", "s16le", 1, 44100, 11025, "c1612b2e324f9bc7efbda885edf5b3572cc6eae077852e6b5fc1118792ca6936"},
	{"caf-ulaw-mono-afconvert.caf", "mulaw", "s16le", 1, 44100, 11025, "af7f3aa6cb4e011f7ea0c158d1f309db4a228840ccc10701e3761fc457e1a8c2"},
}

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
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

// forwardWriter hides the Seek method of a buffer.
type forwardWriter struct{ buf bytes.Buffer }

func (w *forwardWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }

// forwardReader hides every method of a reader but Read.
type forwardReader struct{ r io.Reader }

func (r forwardReader) Read(p []byte) (int, error) { return r.r.Read(p) }

// drainPlanes reads a source to the end.
func drainPlanes[T audio.Sample](t testing.TB, src audio.Source[T], chunk int) audio.Buffer[T] {
	t.Helper()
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
			return out
		}
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if n == 0 {
			t.Fatal("read made no progress")
		}
	}
}

// packPCM interleaves planes in the sample form the reference decoders write
// and returns the SHA-256 of the bytes.
func packPCM[T audio.Sample](planes audio.Buffer[T], pack string) string {
	frames := planes.Frames()
	var width int
	switch pack {
	case "s8":
		width = 1
	case "s16le":
		width = 2
	case "s24le":
		width = 3
	default:
		width = 4
		if pack == "f64le" {
			width = 8
		}
	}
	out := make([]byte, 0, frames*len(planes)*width)
	for i := range frames {
		for ch := range planes {
			switch v := any(planes[ch][i]).(type) {
			case int32:
				out = binary.LittleEndian.AppendUint32(out, uint32(v))[:len(out)+width]
			case float32:
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
			case float64:
				out = binary.LittleEndian.AppendUint64(out, math.Float64bits(v))
			}
		}
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:])
}
