package psid

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"
)

// BenchmarkParseTypical parses one committed PSID v2 tune.
func BenchmarkParseTypical(b *testing.B) {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "Maduplec3.sid"))
	if err != nil {
		b.Skipf("fixture missing: %v", err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(raw); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseHVSC parses every file of the local HVSC tree in one pass.
// It needs BEATGLOW_HVSC_DIR.
func BenchmarkParseHVSC(b *testing.B) {
	root := hvsctest.Dir(b)
	var files [][]byte
	var size int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".sid") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, raw)
		size += int64(len(raw))
		return nil
	})
	if err != nil {
		b.Skipf("HVSC tree unavailable: %v", err)
	}
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, raw := range files {
			if _, err := Parse(raw); err != nil {
				b.Fatal(err)
			}
		}
	}
}
