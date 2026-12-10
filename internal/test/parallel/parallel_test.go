// Package parallel_test is a concurrency smoke test for decoders and encoders.
//
// It replaces the concurrency coverage the golden tests stopped giving under
// -race, because they are skipped there. It must not be skipped under -race:
// the race detector is the point. It decodes with media.NewReader and
// encodes with media.NewWriter.
package parallel_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
)

// root is the module root relative to this package.
const root = "../../.."

// fixtures holds one short fixture per format. Every file is under 1 MB and
// already in the repository, except AIFF, which has no stored fixture and is
// built by aiffFixture.
var fixtures = []struct{ format, path string }{
	{"WAVE", "testdata/wave-float64-stereo.wav"},
	{"AIFF", ""},
	{"FLAC", "testdata/mono-levels-16000.flac"},
	{"Ogg FLAC", "testdata/flac-stereo-24.oga"},
	{"MP3", "testdata/mp3-left-44100.mp3"},
	{"AAC ADTS", "testdata/aac-48000.adts"},
	{"AAC MP4", "testdata/aac-48000-progressive.m4a"},
	{"ALAC", "testdata/alac-left-44100.m4a"},
	{"Opus", "testdata/opus-stereo.opus"},
	{"Vorbis", "testdata/vorbis-stereo.ogg"},
	{"Matroska", "testdata/matroska-pcm-back-right.mka"},
	{"WebM", "testdata/vorbis-stereo.webm"},
	{"AC-3", "internal/dolby/testdata/tones-4.0.ac3"},
	{"E-AC-3", "internal/dolby/testdata/tone-mono.eac3"},
	{"TrueHD", "internal/truehd/testdata/96000-stereo.thd"},
	{"DTS in Matroska", "testdata/matroska-dts-core-51.mka"},
	{"APE", "testdata/ape/fast8.b64"},
	{"WMA", "testdata/wma-standard-v1.wma"},
	{"WavPack DSD", "testdata/wavpack-dsd-dense-stereo.wv"},
	{"MOD", "internal/test/sequencer/mod-verification/reference/testdata/calibration.mod"},
	{"S3M", "internal/test/sequencer/module-replay/testdata/ode-to-joy.s3m"},
	{"XM", "internal/test/sequencer/module-replay/testdata/ode-to-joy.xm"},
	{"IT", "internal/test/sequencer/module-replay/testdata/ode-to-joy.it"},
	{"STM", "testdata/arpeggio-224.stm"},
	{"MTM", "testdata/short-patterns.mtm"},
}

// target is a container and codec pair to exercise.
type target struct{ container, codec string }

// encoders names the container and codec pairs to exercise, by output name.
var encoders = map[string]target{
	"wav":  {"wave", "pcm-s16le"},
	"aiff": {"aiff", "pcm-s16be"},
	"flac": {"flac", "flac"},
	"mp3":  {"mp3", "mp3"},
}

func load(t testing.TB, format, path string) []byte {
	t.Helper()
	if path == "" {
		return aiffFixture()
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("%s: %v", format, err)
	}
	if strings.HasSuffix(path, ".b64") {
		data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
	}
	return data
}

// aiffFixture returns 1000 frames of 16-bit stereo AIFF at 44100 Hz.
func aiffFixture() []byte {
	const frames = 1000
	var b bytes.Buffer
	be32 := func(v uint32) { b.Write([]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}) }
	b.WriteString("FORM")
	be32(4 + 8 + 18 + 8 + 8 + frames*4)
	b.WriteString("AIFF")
	b.WriteString("COMM")
	be32(18)
	b.Write([]byte{0, 2})
	be32(frames)
	b.Write([]byte{0, 16})
	b.Write([]byte{0x40, 0x0e, 0xac, 0x44, 0, 0, 0, 0, 0, 0}) // 44100 as IEEE 80-bit
	b.WriteString("SSND")
	be32(8 + frames*4)
	be32(0)
	be32(0)
	for i := range frames {
		v := int16((i%100 - 50) * 300)
		b.Write([]byte{byte(v >> 8), byte(v), byte(v >> 8), byte(v)})
	}
	return b.Bytes()
}

// decodeAll decodes data to EOF and returns the frame count.
func decodeAll(data []byte) (int, error) {
	d, err := media.NewReader[float32](context.Background(), bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	frames := 0
	for {
		block, err := d.NextBlock()
		frames += block.Frames()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return frames, errors.Join(err, d.Close())
		}
	}
	return frames, d.Close()
}

func TestDecodersParallel(t *testing.T) {
	data := make([][]byte, len(fixtures))
	for i, f := range fixtures {
		data[i] = load(t, f.format, f.path)
	}
	t.Run("subtests", func(t *testing.T) {
		for i, f := range fixtures {
			t.Run(f.format, func(t *testing.T) {
				t.Parallel()
				frames, err := decodeAll(data[i])
				if err != nil {
					t.Fatal(err)
				}
				if frames == 0 {
					t.Fatal("no frames")
				}
			})
		}
	})
	// Burst: every fixture several times at once, including the same bytes
	// from different goroutines.
	t.Run("burst", func(t *testing.T) {
		const copies = 4
		var wg sync.WaitGroup
		errs := make(chan string, len(fixtures)*copies)
		for i, f := range fixtures {
			for range copies {
				wg.Add(1)
				go func() {
					defer wg.Done()
					frames, err := decodeAll(data[i])
					if err != nil {
						errs <- f.format + ": " + err.Error()
					} else if frames == 0 {
						errs <- f.format + ": no frames"
					}
				}()
			}
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Error(e)
		}
	})
}

// memoryWriter is a seekable in-memory destination.
type memoryWriter struct {
	data []byte
	pos  int
}

func (w *memoryWriter) Write(p []byte) (int, error) {
	if end := w.pos + len(p); end > len(w.data) {
		w.data = append(w.data, make([]byte, end-len(w.data))...)
	}
	w.pos += copy(w.data[w.pos:], p)
	return len(p), nil
}

func (w *memoryWriter) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += int64(w.pos)
	case io.SeekEnd:
		offset += int64(len(w.data))
	}
	if offset < 0 {
		return 0, errors.New("negative offset")
	}
	w.pos = int(offset)
	return offset, nil
}

// encode writes a short stereo signal with the named container and codec.
// MP3 takes float32 PCM, the others 16-bit integers.
func encode(name string, to target) ([]byte, error) {
	container, codec, err := lookup(to)
	if err != nil {
		return nil, err
	}
	if name == "mp3" {
		return encodeAs(container, codec, audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			func(v int) float32 { return float32(v) / 32768 })
	}
	return encodeAs(container, codec, audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		func(v int) int16 { return int16(v) })
}

func lookup(to target) (media.MuxContainer, media.EncodeCodec, error) {
	var container media.MuxContainer
	for _, c := range media.Containers() {
		if m, ok := c.(media.MuxContainer); ok && c.Name() == to.container {
			container = m
		}
	}
	if container == nil {
		return nil, nil, errors.New("container " + to.container + " is not registered")
	}
	c, ok := media.LookupCodec(media.CodecID(to.codec))
	if !ok {
		return nil, nil, errors.New("codec " + to.codec + " is not registered")
	}
	codec, ok := c.(media.EncodeCodec)
	if !ok {
		return nil, nil, errors.New("codec " + to.codec + " does not encode")
	}
	return container, codec, nil
}

func encodeAs[T audio.Sample](
	container media.MuxContainer, codec media.EncodeCodec, encoding audio.Encoding, sample func(int) T,
) ([]byte, error) {
	const frames = 4096
	format := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: encoding}
	out := &memoryWriter{}
	e, err := media.NewWriter[T](context.Background(), out, container, codec, format)
	if err != nil {
		return nil, err
	}
	buf := audio.Buffer[T]{make([]T, frames), make([]T, frames)}
	for i := range frames {
		v := (i%64 - 32) * 400
		buf[0][i], buf[1][i] = sample(v), sample(-v)
	}
	for done := 0; done < frames; {
		n, err := e.WriteFrames(audio.Buffer[T]{buf[0][done:], buf[1][done:]})
		if err != nil {
			return nil, errors.Join(err, e.Abort())
		}
		done += n
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return out.data, nil
}

func TestEncodersParallel(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for name, to := range encoders {
		if _, _, err := lookup(to); err != nil {
			t.Fatalf("encoder %q: %v", name, err)
		}
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, err := encode(name, to)
				if err != nil {
					errs <- name + ": " + err.Error()
					return
				}
				// The output must decode again.
				if frames, err := decodeAll(out); err != nil || frames == 0 {
					errs <- name + ": decode of own output failed"
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
