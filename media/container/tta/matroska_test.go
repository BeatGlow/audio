package tta_test

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	ttacodec "github.com/BeatGlow/audio/media/codec/tta"
	"github.com/BeatGlow/audio/media/container/matroska"
)

func matroskaHashes(t testing.TB) map[string]string {
	t.Helper()
	data := readFile(t, "matroska.sha256")
	sums := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			sums[strings.TrimSuffix(f[1], ".pcm")] = f[0]
		}
	}
	return sums
}

// TestMatroskaFFmpegFiles reads the files FFmpeg writes with -c:a copy from
// TTA, which store frames with their CRC and the file header as
// CodecPrivate.
func TestMatroskaFFmpegFiles(t *testing.T) {
	for name, want := range matroskaHashes(t) {
		t.Run(name, func(t *testing.T) {
			data := readFile(t, name+".mka")
			info, err := media.Probe(t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			s := info.Streams[0]
			if info.Container != "matroska" || s.Codec != "tta" || s.NativeID != "A_TTA1" {
				t.Fatalf("probe = %q %+v", info.Container, s)
			}
			for _, forward := range []bool{false, true} {
				var r io.Reader = bytes.NewReader(data)
				if forward {
					r = onlyReader{r}
				}
				f, p, err := planes(t, r)
				if err != nil {
					t.Fatalf("forward=%v: %v", forward, err)
				}
				if got := pcmHash(p, f.Encoding.Bits); got != want {
					t.Errorf("forward=%v: PCM hash %s, want %s", forward, got, want)
				}
			}
		})
	}
}

// TestMatroskaRoundedLength reads a file whose CodecPrivate has a length
// rounded to milliseconds, as FFmpeg writes when the length is not a whole
// number of them. The last frame is shorter than the header says, which the
// bit stream shows.
func TestMatroskaRoundedLength(t *testing.T) {
	data := readFile(t, "matroska-rounded-length.mka")
	_, sums := fixtureHashes(t)
	f, p, err := planes(t, bytes.NewReader(data))
	if len(p[0]) != 1000 {
		t.Fatalf("%d sample frames, error %v", len(p[0]), err)
	}
	if got := pcmHash(p, f.Encoding.Bits); got != sums["mono-16-1000"] {
		t.Errorf("PCM hash %s", got)
	}
	t.Logf("end: %v", err)
}

// ffmpegPCM decodes a file with FFmpeg and returns its hash of PCM at the
// width of the file, or skips the test.
func ffmpegPCM(t *testing.T, data []byte, bits int) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	format := map[int]string{8: "u8", 16: "s16le", 24: "s24le"}[bits]
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-i", "-", "-c:a", "pcm_"+format, "-f", format, "-")
	cmd.Stdin = bytes.NewReader(data)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil || stderr.Len() != 0 {
		t.Fatalf("ffmpeg: %v: %s", err, stderr.String())
	}
	return sumHex(out.Bytes())
}

// writeFile encodes planes into a container with the TTA encoder.
func writeFile(t testing.TB, c media.MuxContainer, format audio.Format, p [][]int32, w io.Writer, o ...media.WriterOption) {
	t.Helper()
	codec, _ := media.LookupCodec(ttacodec.ID)
	wr, err := media.NewWriter[int32](t.Context(), w, c, codec.(media.EncodeCodec), format, o...)
	if err != nil {
		t.Fatal(err)
	}
	buf := make(audio.Buffer[int32], len(p))
	for at := 0; at < len(p[0]); at += 5003 {
		end := min(at+5003, len(p[0]))
		for ch := range buf {
			buf[ch] = p[ch][at:end]
		}
		if n, err := wr.WriteFrames(buf); err != nil || n != end-at {
			t.Fatalf("WriteFrames: %d, %v", n, err)
		}
	}
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMatroskaWrite(t *testing.T) {
	for name, want := range matroskaHashes(t) {
		t.Run(name, func(t *testing.T) {
			f, p, err := planes(t, bytes.NewReader(readFile(t, name+".mka")))
			if err != nil {
				t.Fatal(err)
			}
			for _, known := range []bool{true, false} {
				// A seekable file gets the length of the stream, which
				// FFmpeg reads from the segment duration.
				file, err := os.Create(filepath.Join(t.TempDir(), "out.mka"))
				if err != nil {
					t.Fatal(err)
				}
				var opts []media.WriterOption
				if known {
					opts = append(opts, media.WithFrameCount(int64(len(p[0]))))
				}
				writeFile(t, matroska.Container{}, f, p, file, opts...)
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
				out := &bytes.Buffer{}
				written, err := os.ReadFile(file.Name())
				if err != nil {
					t.Fatal(err)
				}
				out.Write(written)
				f2, p2, err := planes(t, bytes.NewReader(out.Bytes()))
				if err != nil {
					t.Fatalf("known=%v: %v", known, err)
				}
				if got := pcmHash(p2, f2.Encoding.Bits); got != want {
					t.Errorf("known=%v: round trip hash %s, want %s", known, got, want)
				}
				if known {
					if got := ffmpegPCM(t, out.Bytes(), f.Encoding.Bits); got != want {
						t.Errorf("FFmpeg decodes our file to %s, want %s", got, want)
					}
				}
			}
		})
	}
}
