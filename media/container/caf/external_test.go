package caf_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The writer's files must open in the reference tools with the same PCM, the
// same frame count and the same layout as this package reads. Each tool is
// skipped when it is not installed.

func tool(t *testing.T, name string, extra ...string) string {
	t.Helper()
	for _, dir := range extra {
		if path := filepath.Join(dir, name); fileExists(path) {
			return path
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	return path
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// packOf is the sample form the reference decoders write for a case.
func packOf(c muxCase) string {
	switch {
	case c.kind == audio.FloatPCM && c.bits == 32:
		return "f32le"
	case c.kind == audio.FloatPCM:
		return "f64le"
	case c.bits <= 8:
		return "s8"
	case c.bits <= 16:
		return "s16le"
	case c.bits <= 24:
		return "s24le"
	}
	return "s32le"
}

func hashOf(t testing.TB, c muxCase, file []byte) string {
	t.Helper()
	_, planes := decodeCase(t, c, file)
	switch p := planes.(type) {
	case audio.Buffer[int32]:
		return packPCM(p, packOf(c))
	case audio.Buffer[float32]:
		return packPCM(p, packOf(c))
	case audio.Buffer[float64]:
		return packPCM(p, packOf(c))
	}
	return ""
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func externalCases() []muxCase {
	var out []muxCase
	for _, c := range muxCases {
		// 20-bit samples are left-justified in the file, which the tools
		// report as 24-bit values.
		if c.bits == 20 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func TestFFmpegReadsWriterOutput(t *testing.T) {
	ffmpeg := tool(t, "ffmpeg", "/opt/homebrew/bin")
	for _, c := range externalCases() {
		if c.codec == "ima4" {
			continue // ffmpeg 9.0.2 does not open Apple's own IMA4 CAF files.
		}
		t.Run(c.name(), func(t *testing.T) {
			dir := t.TempDir()
			var f memFile
			writeCase(t, c, &f)
			path := filepath.Join(dir, "out.caf")
			if err := os.WriteFile(path, f.buf, 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-i", path, "-f", packOf(c), "-").Output()
			if err != nil {
				t.Fatalf("ffmpeg: %v", err)
			}
			if got, want := sha(out), hashOf(t, c, f.buf); got != want {
				t.Errorf("ffmpeg decodes %d bytes with hash %s, this package %s", len(out), got, want)
			}
			// The forward-only form is a different file for streamed and
			// tabled formats, so check it as well.
			var fw forwardWriter
			writeCase(t, c, &fw)
			path = filepath.Join(dir, "forward.caf")
			if err := os.WriteFile(path, fw.buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err = exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-i", path, "-f", packOf(c), "-").Output()
			if err != nil {
				t.Fatalf("ffmpeg on the forward-only file: %v", err)
			}
			if got, want := sha(out), hashOf(t, c, f.buf); got != want {
				t.Errorf("ffmpeg decodes the forward-only file with hash %s, want %s", got, want)
			}
		})
	}
}

var (
	infoFrames = regexp.MustCompile(`audio (\d+) valid frames \+ (\d+) priming \+ (\d+) remainder`)
	infoFormat = regexp.MustCompile(`Data format:\s+(\d+) ch,\s+(\d+) Hz`)
	infoLayout = regexp.MustCompile(`Channel layout: (.*)`)
)

func TestAfconvertReadsWriterOutput(t *testing.T) {
	afinfo := tool(t, "afinfo", "/usr/bin")
	afconvert := tool(t, "afconvert", "/usr/bin")
	layouts := map[int]string{1: "Mono", 2: "Stereo (L R)", 6: "5.1 (L R C LFE Rls Rrs)"}
	for _, c := range externalCases() {
		t.Run(c.name(), func(t *testing.T) {
			dir := t.TempDir()
			for _, form := range []string{"seekable", "forward"} {
				var file []byte
				if form == "seekable" {
					var f memFile
					writeCase(t, c, &f)
					file = f.buf
				} else {
					var f forwardWriter
					writeCase(t, c, &f)
					file = f.buf.Bytes()
				}
				path := filepath.Join(dir, form+".caf")
				if err := os.WriteFile(path, file, 0o644); err != nil {
					t.Fatal(err)
				}
				text, err := exec.CommandContext(t.Context(), afinfo, path).CombinedOutput()
				if err != nil {
					t.Fatalf("%s: afinfo: %v\n%s", form, err, text)
				}
				if m := infoFormat.FindSubmatch(text); m == nil || string(m[1]) != strconv.Itoa(len(c.layout)) || string(m[2]) != strconv.Itoa(c.rate) {
					t.Errorf("%s: afinfo format line %q", form, m)
				}
				if m := infoFrames.FindSubmatch(text); m == nil || string(m[1]) != strconv.Itoa(c.frames) {
					t.Errorf("%s: afinfo frames %q, want %d", form, m, c.frames)
				}
				if m := infoLayout.FindSubmatch(text); len(c.layout) > 2 && (m == nil || string(m[1]) != layouts[len(c.layout)]) {
					t.Errorf("%s: afinfo layout %q, want %s", form, m, layouts[len(c.layout)])
				}
				if c.codec == "ima4" || c.bits == 8 {
					continue // afconvert cannot write the 8-bit WAVE form; IMA4 differs from this codec.
				}
				wav := filepath.Join(dir, form+".wav")
				dataFormat := map[string]string{"s16le": "LEI16", "s24le": "LEI24", "s32le": "LEI32", "f32le": "LEF32", "f64le": "LEF64"}[packOf(c)]
				if out, err := exec.CommandContext(t.Context(), afconvert, "-f", "WAVE", "-d", dataFormat, path, wav).CombinedOutput(); err != nil {
					t.Fatalf("%s: afconvert: %v\n%s", form, err, out)
				}
				decoded, err := os.ReadFile(wav)
				if err != nil {
					t.Fatal(err)
				}
				pcm, err := waveData(decoded)
				if err != nil {
					t.Fatal(err)
				}
				if got, want := sha(pcm), hashOf(t, c, file); got != want {
					t.Errorf("%s: afconvert decodes %d bytes with hash %s, this package %s", form, len(pcm), got, want)
				}
			}
		})
	}
}

// waveData returns the sample bytes of a RIFF WAVE file.
func waveData(b []byte) ([]byte, error) {
	if len(b) < 12 || !bytes.Equal(b[:4], []byte("RIFF")) {
		return nil, fmt.Errorf("not a WAVE file")
	}
	for pos := 12; pos+8 <= len(b); {
		size := int(binary.LittleEndian.Uint32(b[pos+4:]))
		if string(b[pos:pos+4]) == "data" {
			return b[pos+8 : min(pos+8+size, len(b))], nil
		}
		pos += 8 + size + size%2
	}
	return nil, fmt.Errorf("no data chunk")
}

var _ = media.NoTime
