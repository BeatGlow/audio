package matroska_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/alac"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// The digests are those of ffmpeg's decode of the same PCM: s16le for the
// 16-bit file and s32le for the 24-bit one. See testdata/README.md.
const (
	alacDigest16 = "0d2789e9a8151c814bfbce8c0ba6133587737052b9b7f67505419af02cff116f"
	alacDigest24 = "50edbfaee9a117b7c5aca011d22dd8fcfe77ccd98c5b9acb7f2579928e9ba8f8"
)

func alacFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readPCM(t testing.TB, data []byte) (media.Reader[int32], [][]int32) {
	t.Helper()
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, readAllPlanes(t, r)
}

func readAllPlanes(t testing.TB, r media.Reader[int32]) [][]int32 {
	t.Helper()
	out := make([][]int32, len(r.PCMFormat().Layout))
	buf := make(audio.Buffer[int32], len(out))
	for ch := range buf {
		buf[ch] = make([]int32, 333)
	}
	for {
		n, err := r.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err != nil {
			return out
		}
	}
}

func digest(pcm [][]int32, width int, shift uint) string {
	h := sha256.New()
	for i := range pcm[0] {
		for _, plane := range pcm {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], uint32(plane[i]<<shift))
			_, _ = h.Write(b[:width])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestALACRead(t *testing.T) {
	for _, tc := range []struct {
		name         string
		channels     int
		rate, bits   int
		frames       int
		digest       string
		width, shift int
	}{
		{"alac-stereo-16-44100.mka", 2, 44100, 16, 17640, alacDigest16, 2, 0},
		{"alac-51-24-48000.mka", 6, 48000, 24, 14400, alacDigest24, 4, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, pcm := readPCM(t, alacFixture(t, tc.name))
			f := r.PCMFormat()
			if f.RateHz != tc.rate || len(f.Layout) != tc.channels || f.Encoding.Bits != tc.bits || len(pcm[0]) != tc.frames {
				t.Fatalf("format %+v, %d frames", f, len(pcm[0]))
			}
			if n, ok := any(r).(audio.FrameCounter).FrameCount(); !ok || n != int64(tc.frames) {
				t.Errorf("count %d/%v", n, ok)
			}
			if got := digest(pcm, tc.width, uint(tc.shift)); got != tc.digest {
				t.Errorf("digest %s, ffmpeg %s", got, tc.digest)
			}
			d, err := matroska.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(alacFixture(t, tc.name)), Size: -1}, media.DemuxOptions{})
			if err != nil {
				t.Fatal(err)
			}
			s := d.Streams()[0]
			if s.Codec != "alac" || s.NativeID != "A_ALAC" || len(s.Config) != 24 || s.TimeBase != tc.rate {
				t.Errorf("stream %+v", s)
			}
			// Forward-only input decodes the same.
			fr, err := media.NewReader[int32](t.Context(), struct{ io.Reader }{bytes.NewReader(alacFixture(t, tc.name))})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fr.Close() }()
			if got := readAllPlanes(t, fr); digest(got, tc.width, uint(tc.shift)) != tc.digest {
				t.Error("forward-only decode differs")
			}
		})
	}
}

// TestALACPrivateWithAtom reads a track whose CodecPrivate keeps the 12-byte
// atom header, as some writers leave it.
func TestALACPrivateWithAtom(t *testing.T) {
	data := alacFixture(t, "alac-stereo-16-44100.mka")
	// CodecPrivate is the element 0x63A2 with a one-byte size of 24.
	i := bytes.Index(data, []byte{0x63, 0xa2, 0x98})
	if i < 0 {
		t.Fatal("no CodecPrivate")
	}
	atom := append(binary.BigEndian.AppendUint32(nil, 36), "alac\x00\x00\x00\x00"...)
	// The size byte becomes 36 and every enclosing element grows by 12. The
	// track entry and tracks element sizes are patched by walking up.
	patched := growElements(t, data, i, atom)
	_, a := readPCM(t, data)
	_, b := readPCM(t, patched)
	if digest(a, 2, 0) != digest(b, 2, 0) || len(b[0]) != 17640 {
		t.Error("the atom form decodes differently")
	}
}

// growElements inserts bytes after the header of the element at i and fixes
// the sizes of the Segment, Tracks and TrackEntry elements that contain it.
// The test files use short sizes for the first two and a known layout, so
// the walk is by element ID.
func growElements(t *testing.T, data []byte, i int, extra []byte) []byte {
	t.Helper()
	out := append(append(append([]byte(nil), data[:i+3]...), extra...), data[i+3:]...)
	out[i+2] = 0x80 | byte(24+len(extra))
	patchSize := func(id []byte) {
		j := bytes.LastIndex(out[:i], id)
		if j < 0 {
			t.Fatalf("no element %x", id)
		}
		k := j + len(id)
		width := 1
		for mask := byte(0x80); out[k]&mask == 0; mask >>= 1 {
			width++
		}
		var size uint64
		size = uint64(out[k] & (0xff >> width))
		for n := 1; n < width; n++ {
			size = size<<8 | uint64(out[k+n])
		}
		size += uint64(len(extra))
		for n := width - 1; n >= 1; n-- {
			out[k+n] = byte(size)
			size >>= 8
		}
		out[k] = out[k]&^(0xff>>width) | byte(size)
	}
	patchSize([]byte{0xae})                   // TrackEntry
	patchSize([]byte{0x16, 0x54, 0xae, 0x6b}) // Tracks
	patchSize([]byte{0x18, 0x53, 0x80, 0x67}) // Segment
	return out
}

func TestALACSeek(t *testing.T) {
	data := alacFixture(t, "alac-stereo-16-44100.mka")
	_, full := readPCM(t, data)
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	for _, target := range []int{0, 1, 4095, 4096, 9000, 17639, 17640} {
		if err := rd.(audio.FrameSeeker).SeekFrame(int64(target)); err != nil {
			t.Fatalf("seek %d: %v", target, err)
		}
		tail := readAllPlanes(t, rd)
		if len(tail[0]) != len(full[0])-target {
			t.Fatalf("seek %d: %d frames", target, len(tail[0]))
		}
		for ch := range tail {
			for i := range tail[ch] {
				if tail[ch][i] != full[ch][target+i] {
					t.Fatalf("seek %d: channel %d frame %d", target, ch, i)
				}
			}
		}
	}
}

func TestALACWrite(t *testing.T) {
	c, ok := media.LookupCodec("alac")
	if !ok {
		t.Fatal("alac not registered")
	}
	if !(matroska.Container{}).Accepts("alac") || (matroska.WebM{}).Accepts("alac") {
		t.Fatal("Accepts")
	}
	for _, tc := range []struct {
		name         string
		digest       string
		width, shift int
	}{
		{"alac-stereo-16-44100.mka", alacDigest16, 2, 0},
		{"alac-51-24-48000.mka", alacDigest24, 4, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, pcm := readPCM(t, alacFixture(t, tc.name))
			f := src.PCMFormat()
			out := &memFile{}
			w, err := media.NewWriter[int32](t.Context(), out, matroska.Container{}, c.(media.EncodeCodec), f)
			if err != nil {
				t.Fatal(err)
			}
			buf := make(audio.Buffer[int32], len(pcm))
			for done := 0; done < len(pcm[0]); {
				n := min(5000, len(pcm[0])-done)
				for ch := range buf {
					buf[ch] = pcm[ch][done : done+n]
				}
				if _, err := w.WriteFrames(buf); err != nil {
					t.Fatal(err)
				}
				done += n
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			back, got := readPCM(t, out.buf)
			if !back.PCMFormat().Equal(f) || digest(got, tc.width, uint(tc.shift)) != tc.digest {
				t.Errorf("read back %+v, digest differs", back.PCMFormat())
			}
			if n, ok := any(back).(audio.FrameCounter).FrameCount(); !ok || n != int64(len(pcm[0])) {
				t.Errorf("count %d/%v", n, ok)
			}
			if _, err := exec.LookPath("ffmpeg"); err != nil {
				t.Log("ffmpeg not installed: skipping the external decode")
				return
			}
			file := filepath.Join(t.TempDir(), "out.mka")
			if err := os.WriteFile(file, out.buf, 0o600); err != nil {
				t.Fatal(err)
			}
			format := "s16le"
			if tc.width == 4 {
				format = "s32le"
			}
			raw, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-f", format, "-").Output()
			if err != nil {
				t.Fatalf("ffmpeg: %v", err)
			}
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != tc.digest {
				t.Error("ffmpeg decodes the written file differently")
			}
		})
	}
}
