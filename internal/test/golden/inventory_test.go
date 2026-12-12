package golden_test

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// repositoryRoot is the module root relative to this package.
const repositoryRoot = "../../.."

type fixtureKind string

const (
	containerFixture fixtureKind = "container" // Opened as is.
	base64Fixture    fixtureKind = "base64"    // Base64 text of an input.
	gzipFixture      fixtureKind = "gzip"      // Compressed disc image.
	alacFixture      fixtureKind = "alac"      // ALAC cookie and packets.
	opusFixture      fixtureKind = "opus"      // OpusHead and packets.
	dtsFixture       fixtureKind = "dts"       // Elementary DTS frames.
	referenceFile    fixtureKind = ""          // Expected output or notes.
)

type fixture struct {
	path string // Relative to the repository root, with slashes.
	kind fixtureKind
}

// classify reports how a testdata file takes part. ok is false for a file
// type nobody has classified.
func classify(path string) (kind fixtureKind, ok bool) {
	name := filepath.Base(path)
	for _, suffix := range []string{
		".f32le", ".f32le.gz", ".json", ".s16le", ".s16le.gz", ".csv", ".csv.gz", ".md", ".py", ".sha256",
		".sf2", ".sid",
	} {
		if strings.HasSuffix(name, suffix) {
			return referenceFile, true
		}
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ac3", ".adts", ".aif", ".aifc", ".aiff", ".ape", ".caf", ".dff", ".dsf", ".dtshd", ".eac3", ".flac",
		".it", ".loas", ".m2ts", ".m4a", ".mid", ".mka", ".mod", ".mp3", ".mp4", ".mtm", ".oga", ".ogg", ".opus",
		".rmi", ".s3m", ".stm", ".thd", ".ts", ".tta", ".wav", ".webm", ".wma", ".wv", ".xm":
		return containerFixture, true
	case ".dts":
		return dtsFixture, true
	case ".b64":
		return base64Fixture, true
	case ".bin":
		return alacFixture, strings.HasPrefix(name, "alac-")
	case ".opuspack":
		return opusFixture, true
	}
	if strings.HasSuffix(name, ".iso.gz") {
		return gzipFixture, true
	}
	return referenceFile, false
}

// inventory lists every fixture in the repository's testdata directories.
func inventory(t *testing.T) (fixtures []fixture, references int) {
	t.Helper()
	err := filepath.WalkDir(repositoryRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(repositoryRoot, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if d.IsDir() {
			// Hidden directories hold repository state and worktrees.
			if relative != "." && strings.HasPrefix(d.Name(), ".") || relative == "internal/test/golden" {
				return filepath.SkipDir
			}
			// A nested module, such as testdata/heavy, holds optional Git
			// LFS fixtures that are checked by their own tests.
			if relative != "." {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.Contains("/"+relative, "/testdata/") || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		kind, ok := classify(relative)
		if !ok {
			t.Errorf("unclassified testdata file %s", relative)
			return nil
		}
		if kind == referenceFile {
			references++
			return nil
		}
		fixtures = append(fixtures, fixture{path: relative, kind: kind})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(fixtures, func(a, b fixture) int { return strings.Compare(a.path, b.path) })
	return fixtures, references
}

// recordName gives each fixture a flat file name.
func (f fixture) recordName() string {
	return "fixtures/" + strings.ReplaceAll(f.path, "/", "__")
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repositoryRoot, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/")) {
		t.Fatalf("%s is a Git LFS pointer. Run git lfs pull", path)
	}
	return data
}

// content returns the input bytes of a fixture after removing any storage
// encoding.
func (f fixture) content(t *testing.T) []byte {
	t.Helper()
	data := readFixture(t, f.path)
	switch f.kind {
	case base64Fixture:
		decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(data)), ""))
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	case gzipFixture:
		compressed, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := io.ReadAll(compressed)
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	return data
}

func (f fixture) packets(t *testing.T) packetStream {
	t.Helper()
	data := f.content(t)
	switch f.kind {
	case dtsFixture:
		return packetStream{codec: "dts", data: data}
	case opusFixture:
		const headSize = 19
		if len(data) < headSize {
			t.Fatal("short Opus packet fixture")
		}
		out := packetStream{codec: "opus", config: data[:headSize]}
		for rest := data[headSize:]; len(rest) != 0; {
			if len(rest) < 2 || int(binary.BigEndian.Uint16(rest)) > len(rest)-2 {
				t.Fatal("damaged Opus packet fixture")
			}
			size := int(binary.BigEndian.Uint16(rest))
			out.packets = append(out.packets, rest[2:2+size])
			rest = rest[2+size:]
		}
		return out
	case alacFixture:
		const cookieSize = 24
		// The name ends in the presentation frame count.
		stem := strings.TrimSuffix(filepath.Base(f.path), ".bin")
		frames, err := strconv.ParseInt(stem[strings.LastIndexByte(stem, '-')+1:], 10, 64)
		if err != nil || len(data) < cookieSize {
			t.Fatal("unrecognized ALAC packet fixture")
		}
		out := packetStream{codec: "alac", config: data[:cookieSize], frames: frames}
		for rest := data[cookieSize:]; len(rest) != 0; {
			if len(rest) < 4 || uint64(binary.BigEndian.Uint32(rest)) > uint64(len(rest)-4) {
				t.Fatal("damaged ALAC packet fixture")
			}
			size := int(binary.BigEndian.Uint32(rest))
			out.packets = append(out.packets, rest[4:4+size])
			rest = rest[4+size:]
		}
		return out
	}
	t.Fatalf("%s has no packet form", f.path)
	return packetStream{}
}
