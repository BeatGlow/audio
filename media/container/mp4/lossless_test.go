package mp4_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/dts"
	_ "github.com/BeatGlow/audio/media/codec/flac"
	_ "github.com/BeatGlow/audio/media/container/dts"
	"github.com/BeatGlow/audio/media/container/mp4"
)

func newFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pcmDigest hashes planes as interleaved little-endian samples of the given
// width, shifted left so that 24-bit samples fill 32 bits as ffmpeg's s32le
// output does.
func pcmDigest(pcm audio.Buffer[int32], width int, shift uint) string {
	h := sha256.New()
	for i := range pcm[0] {
		for _, plane := range pcm {
			v := uint32(plane[i] << shift)
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], v)
			_, _ = h.Write(b[:width])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The expected digests come from ffmpeg's decoder. See testdata/README.md.
const (
	digestFLAC16 = "0d2789e9a8151c814bfbce8c0ba6133587737052b9b7f67505419af02cff116f" // s16le
	digestFLAC24 = "50edbfaee9a117b7c5aca011d22dd8fcfe77ccd98c5b9acb7f2579928e9ba8f8" // s32le
	digestXLL51  = "66e3589c88257c786294d58b910f475402849dbc38a7131135df0ebe82ec8f58" // s32le
)

func readInt32(t testing.TB, data []byte) (media.Reader[int32], audio.Buffer[int32]) {
	t.Helper()
	r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, drain[int32](t, r, 777)
}

func TestFLACRead(t *testing.T) {
	for _, tc := range []struct {
		name         string
		channels     int
		rate, bits   int
		frames       int
		digest       string
		width, shift int
	}{
		{"flac-stereo-16-44100.mp4", 2, 44100, 16, 17640, digestFLAC16, 2, 0},
		{"flac-51-24-48000.mp4", 6, 48000, 24, 14400, digestFLAC24, 4, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, pcm := readInt32(t, newFixture(t, tc.name))
			f := r.PCMFormat()
			if f.RateHz != tc.rate || len(f.Layout) != tc.channels || f.Encoding.Bits != tc.bits || pcm.Frames() != tc.frames {
				t.Fatalf("format %+v, %d frames", f, pcm.Frames())
			}
			if n, ok := any(r).(audio.FrameCounter).FrameCount(); !ok || n != int64(tc.frames) {
				t.Errorf("count %d/%v", n, ok)
			}
			if got := pcmDigest(pcm, tc.width, uint(tc.shift)); got != tc.digest {
				t.Errorf("digest %s, ffmpeg %s", got, tc.digest)
			}
		})
	}
	d := openDemux(t, newFixture(t, "flac-stereo-16-44100.mp4"))
	s := d.Streams()[0]
	if s.Codec != "flac" || s.NativeID != "fLaC" || len(s.Config) != 34 || s.TimeBase != 44100 {
		t.Fatalf("stream %+v", s)
	}
}

func openDemux(t testing.TB, data []byte) media.Demuxer {
	t.Helper()
	d, err := mp4.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestFLACSeek(t *testing.T) {
	data := newFixture(t, "flac-stereo-16-44100.mp4")
	_, full := readInt32(t, data)
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	for _, target := range []int{0, 1, 4095, 4096, 9000, 17639, 17640} {
		if err := rd.(audio.FrameSeeker).SeekFrame(int64(target)); err != nil {
			t.Fatalf("seek %d: %v", target, err)
		}
		tail := drain[int32](t, rd, 500)
		if tail.Frames() != full.Frames()-target {
			t.Fatalf("seek %d: %d frames", target, tail.Frames())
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

// TestFLACWrite writes the decoded fixtures with the muxer and reads them back,
// then has ffmpeg decode the result when it is installed.
func TestFLACWrite(t *testing.T) {
	flacCodec, ok := media.LookupCodec("flac")
	if !ok {
		t.Fatal("flac not registered")
	}
	for _, tc := range []struct {
		name         string
		digest       string
		width, shift int
	}{
		{"flac-stereo-16-44100.mp4", digestFLAC16, 2, 0},
		{"flac-51-24-48000.mp4", digestFLAC24, 4, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, pcm := readInt32(t, newFixture(t, tc.name))
			f := src.PCMFormat()
			out := &memFile{}
			w, err := media.NewWriter[int32](t.Context(), out, mp4.Container{}, flacCodec.(media.EncodeCodec), f, media.WithFrameCount(int64(pcm.Frames())))
			if err != nil {
				t.Fatal(err)
			}
			if err := writeBatches[int32](w, pcm, 3001); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			back, got := readInt32(t, out.buf)
			if !back.PCMFormat().Equal(f) {
				t.Errorf("format %+v, wrote %+v", back.PCMFormat(), f)
			}
			if pcmDigest(got, tc.width, uint(tc.shift)) != tc.digest {
				t.Error("PCM read back differs")
			}
			d := openDemux(t, out.buf)
			if s := d.Streams()[0]; s.Frames != int64(pcm.Frames()) || s.Codec != "flac" {
				t.Errorf("stream %+v", s)
			}
			if _, err := exec.LookPath("ffmpeg"); err != nil {
				t.Log("ffmpeg not installed: skipping the external decode")
				return
			}
			file := filepath.Join(t.TempDir(), "out.mp4")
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

func TestFLACWriteRefusals(t *testing.T) {
	if !(mp4.Container{}).Accepts("flac") || (mp4.Container{}).Accepts("dts") {
		t.Fatal("Accepts")
	}
	m, ok := media.Mappings(mp4.Name), false
	for _, x := range m {
		if x.Codec() == "dts" {
			ok = true
			if _, _, err := x.Describe(media.Stream{Codec: "dts"}); err == nil {
				t.Error("DTS Describe succeeded")
			}
		}
	}
	if !ok {
		t.Fatal("no dts mapping")
	}
}

// entry replaces the mp4a sample entry of an ffmpeg DTS file with another
// sample entry type and a ddts box, and fixes the sizes of the boxes above
// it. The movie box follows the media data, so no offset changes.
func rewriteEntry(t *testing.T, data []byte, entry string) []byte {
	t.Helper()
	at := bytes.Index(data, []byte("mp4a"))
	if at < 4 {
		t.Fatal("no mp4a entry")
	}
	start := at - 4
	size := int(binary.BigEndian.Uint32(data[start:]))
	old := data[start : start+size]
	// The AudioSampleEntry fields are the first 28 bytes of the body.
	ddts := make([]byte, 8, 28)
	binary.BigEndian.PutUint32(ddts, 28)
	copy(ddts[4:], "ddts")
	ddts = append(ddts, make([]byte, 20)...)
	binary.BigEndian.PutUint32(ddts[8:], 48000)
	fresh := append(binary.BigEndian.AppendUint32(nil, uint32(8+28+len(ddts))), entry...)
	fresh = append(fresh, old[8:8+28]...)
	fresh = append(fresh, ddts...)
	delta := len(fresh) - len(old)
	out := append(append(append([]byte(nil), data[:start]...), fresh...), data[start+size:]...)
	// Grow every box that holds the entry: moov, trak, mdia, minf, stbl, stsd.
	for _, kind := range []string{"stsd", "stbl", "minf", "mdia", "trak", "moov"} {
		i := bytes.LastIndex(out[:start], []byte(kind))
		if i < 4 {
			t.Fatalf("no %s", kind)
		}
		binary.BigEndian.PutUint32(out[i-4:], uint32(int(binary.BigEndian.Uint32(out[i-4:]))+delta))
	}
	return out
}

func TestDTSRead(t *testing.T) {
	core := newFixture(t, "dts-core-mono.mp4")
	xll := newFixture(t, "dts-xll-51.mp4")
	for _, tc := range []struct {
		name   string
		data   []byte
		native string
		xll    bool
	}{
		{"ffmpeg core", core, "mp4a", false},
		{"ffmpeg xll", xll, "mp4a", true},
		{"dtsc", rewriteEntry(t, core, "dtsc"), "dtsc", false},
		{"dtsh", rewriteEntry(t, core, "dtsh"), "dtsh", false},
		{"dtsl", rewriteEntry(t, xll, "dtsl"), "dtsl", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openDemux(t, tc.data)
			s := d.Streams()[0]
			if s.Codec != "dts" || s.NativeID != tc.native || s.TimeBase != 48000 {
				t.Fatalf("stream %+v", s)
			}
			r, pcm := readInt32(t, tc.data)
			if tc.xll {
				if pcm.Frames() != 3072 || pcmDigest(pcm, 4, 8) != digestXLL51 {
					t.Errorf("%d frames, digest differs from ffmpeg", pcm.Frames())
				}
			} else if pcm.Frames() != 3072 || len(r.PCMFormat().Layout) != 1 {
				t.Errorf("%d frames, %+v", pcm.Frames(), r.PCMFormat())
			}
		})
	}
	// The same stream outside the container.
	t.Run("raw parity", func(t *testing.T) {
		raw, err := os.ReadFile("../../../internal/dts/testdata/xll-51.dts")
		if err != nil {
			t.Fatal(err)
		}
		_, a := readInt32(t, raw)
		_, b := readInt32(t, xll)
		if a.Frames() != b.Frames() || pcmDigest(a, 4, 0) != pcmDigest(b, 4, 0) {
			t.Error("MP4 and raw decodes differ")
		}
	})
	t.Run("Express entry with Core data", func(t *testing.T) {
		d := openDemux(t, rewriteEntry(t, core, "dtse"))
		// The entry names DTS Express, but the mapping identifies the stream
		// from its first access unit, which here is Core data the decoder takes.
		if s := d.Streams()[0]; s.Codec != "dts" || s.NativeID != "dtse" {
			t.Errorf("stream %+v", s)
		}
	})
}

func TestDTSSeek(t *testing.T) {
	data := newFixture(t, "dts-xll-51.mp4")
	_, full := readInt32(t, data)
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	for _, target := range []int{0, 1024, 1500, 2048, 3071} {
		if err := rd.(audio.FrameSeeker).SeekFrame(int64(target)); err != nil {
			t.Fatalf("seek %d: %v", target, err)
		}
		tail := drain[int32](t, rd, 400)
		if tail.Frames() != full.Frames()-target {
			t.Fatalf("seek %d: %d frames", target, tail.Frames())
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
