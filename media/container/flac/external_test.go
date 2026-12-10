package flac_test

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// These tests use the reference encoder, flac, when it is installed. They
// check the demuxer on frames from another encoder, with linear prediction,
// stereo decorrelation and seek tables, and check this package's own output
// with the reference decoder's verifier.

func lookFlac() (string, error) { return exec.LookPath("flac") }

func requireFlac(t testing.TB) string {
	t.Helper()
	path, err := lookFlac()
	if err != nil {
		t.Skip("the flac tool is not installed")
	}
	return path
}

// rawPCM interleaves planes as signed little-endian samples of whole bytes.
func rawPCM(in audio.Buffer[int32], bits int) []byte {
	width := (bits + 7) / 8
	var out []byte
	for i := range in.Frames() {
		for _, plane := range in {
			out = binary.LittleEndian.AppendUint32(out, uint32(plane[i]))[:len(out)+width]
		}
	}
	return out
}

// referenceEncode runs flac on raw PCM of the given format.
func referenceEncode(t testing.TB, f audio.Format, in audio.Buffer[int32], args ...string) []byte {
	t.Helper()
	tool := requireFlac(t)
	dir := t.TempDir()
	raw, out := filepath.Join(dir, "in.raw"), filepath.Join(dir, "out.flac")
	if err := os.WriteFile(raw, rawPCM(in, f.Encoding.Bits), 0o600); err != nil {
		t.Fatal(err)
	}
	all := append([]string{"-s", "-f", "--force-raw-format", "--endian=little", "--sign=signed",
		fmt.Sprintf("--channels=%d", len(f.Layout)), fmt.Sprintf("--bps=%d", f.Encoding.Bits),
		fmt.Sprintf("--sample-rate=%d", f.RateHz), "-o", out}, args...)
	all = append(all, raw)
	if msg, err := exec.Command(tool, all...).CombinedOutput(); err != nil {
		t.Fatalf("flac %v: %v\n%s", args, err, msg)
	}
	file, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// referenceVerify decodes a file with flac -t, which checks every frame and
// the MD5 checksum of STREAMINFO.
func referenceVerify(t testing.TB, file []byte) {
	t.Helper()
	tool := requireFlac(t)
	path := filepath.Join(t.TempDir(), "in.flac")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(tool, "-t", "-s", "-w", path).CombinedOutput(); err != nil {
		t.Fatalf("flac -t: %v\n%s", err, msg)
	}
}

func TestReferenceEncoderFiles(t *testing.T) {
	requireFlac(t)
	type tc struct {
		name   string
		format audio.Format
		frames int
		args   []string
	}
	stereo16 := signedFormat(44100, audio.StereoLayout, 16)
	cases := []tc{
		{"default", stereo16, 50000, nil},
		{"fast", stereo16, 50000, []string{"-0"}},
		{"best", stereo16, 50000, []string{"-8", "-e"}},
		{"mid-side", stereo16, 50000, []string{"-M"}},
		{"small blocks", stereo16, 20000, []string{"-b", "16", "--lax"}},
		{"blocks of 192", stereo16, 20000, []string{"-b", "192"}},
		{"odd blocks", stereo16, 20000, []string{"-b", "1000"}},
		{"large blocks", stereo16, 80000, []string{"-b", "16384", "-l", "12", "--lax"}},
		{"no seek table", stereo16, 50000, []string{"--no-seektable"}},
		{"dense seek table", stereo16, 50000, []string{"-S", "4096x"}},
		{"padding", stereo16, 50000, []string{"-P", "2048"}},
		{"mono 8-bit", signedFormat(8000, audio.MonoLayout, 8), 30000, nil},
		{"mono 24-bit", signedFormat(96000, audio.MonoLayout, 24), 30000, nil},
		{"stereo 24-bit", signedFormat(192000, audio.StereoLayout, 24), 30000, []string{"-5"}},
		{"3 channels", signedFormat(48000, audio.LayoutFromMask(3, 0), 16), 20000, nil},
		{"5.1", signedFormat(48000, audio.LayoutFromMask(6, 0x3f), 24), 20000, nil},
		{"8 channels", signedFormat(48000, audio.LayoutFromMask(8, 0), 16), 15000, nil},
		{"one frame", stereo16, 1, nil},
		{"one block", stereo16, 4096, nil},
		{"block and one", stereo16, 4097, nil},
		{"tiny rate", signedFormat(1000, audio.StereoLayout, 16), 5000, nil},
		{"unusual rate", signedFormat(88200, audio.StereoLayout, 16), 9000, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := signal(c.format, c.frames)
			file := referenceEncode(t, c.format, in, c.args...)
			checkDecode(t, file, c.format, in, false)
		})
	}
}

// TestReferenceDecoderVerifiesOutput runs flac -t on what the new encoder
// writes: the frame checksums and the MD5 checksum in STREAMINFO.
func TestReferenceDecoderVerifiesOutput(t *testing.T) {
	requireFlac(t)
	n := 0
	for _, f := range encodeFormats() {
		if f.RateHz > 192000 || f.Encoding.Bits < 4 {
			continue
		}
		for _, frames := range []int{0, 1, 4097, 9000} {
			in := signal(f, frames)
			for _, forward := range []bool{false, true} {
				var file []byte
				var err error
				if forward {
					var b bytes.Buffer
					err = newEncode(t.Context(), struct{ io.Writer }{&b}, f, in, media.WithFrameCount(int64(frames)), media.WithMetadata(testMetadata()))
					file = b.Bytes()
				} else {
					m := &memFile{}
					err = newEncode(t.Context(), m, f, in, media.WithMetadata(testMetadata()))
					file = m.buf
				}
				if err != nil {
					t.Fatal(err)
				}
				if forward || frames == 0 {
					// There is no MD5 checksum or no length. flac -t warns, and -w makes
					// the warning an error, so check the frames alone.
					checkFramesWithReference(t, file)
				} else {
					referenceVerify(t, file)
				}
				n++
			}
		}
		if testing.Short() {
			break
		}
	}
	t.Logf("flac -t accepted %d files", n)
}

func checkFramesWithReference(t testing.TB, file []byte) {
	t.Helper()
	tool := requireFlac(t)
	path := filepath.Join(t.TempDir(), "in.flac")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(tool, "-t", "-s", path).CombinedOutput(); err != nil {
		t.Fatalf("flac -t: %v\n%s", err, msg)
	}
}

// TestStreamInfoChecksum checks the MD5 checksum against an independent
// computation over the source samples.
func TestStreamInfoChecksum(t *testing.T) {
	for _, bits := range []int{8, 12, 16, 20, 24, 32} {
		f := signedFormat(44100, audio.LayoutFromMask(3, 0), bits)
		in := signal(f, 10000)
		m := &memFile{}
		if err := newEncode(t.Context(), m, f, in, media.WithFrameCount(10000)); err != nil {
			t.Fatal(err)
		}
		sum := md5.New()
		width := (bits + 7) / 8
		for i := range in.Frames() {
			for _, plane := range in {
				sum.Write(binary.LittleEndian.AppendUint32(nil, uint32(plane[i]))[:width])
			}
		}
		if got := m.buf[8+18 : 8+34]; !bytes.Equal(got, sum.Sum(nil)) {
			t.Errorf("%d bits: MD5 = %x, want %x", bits, got, sum.Sum(nil))
		}
	}
}
