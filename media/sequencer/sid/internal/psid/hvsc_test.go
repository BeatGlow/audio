package psid

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"
)

// hvscDefault is the local HVSC tree; BEATGLOW_HVSC_DIR overrides it.

// TestParseHVSC parses every .sid file of the HVSC tree that
// BEATGLOW_HVSC_DIR names.
func TestParseHVSC(t *testing.T) {
	root := hvsctest.Dir(t)
	var total int
	var failures []string
	versions := map[uint16]int{}
	layouts := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".sid") {
			return nil
		}
		total++
		b, err := os.ReadFile(path)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: read: %v", path, err))
			return nil
		}
		f, err := Parse(b)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", path, err))
			return nil
		}
		versions[f.Version]++
		if f.Version >= 5 {
			layouts[fmt.Sprintf("layout %d mode %d, %d SIDs", f.PanLayout, f.PanMode, len(f.SIDAddrs)+1)]++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	t.Logf("parsed %d files, %d failed; versions %v", total, len(failures), versions)
	if len(layouts) > 0 {
		t.Logf("version 5 panning: %v", layouts)
	}
	for i, msg := range failures {
		if i == 50 {
			t.Logf("... %d more", len(failures)-50)
			break
		}
		t.Log(msg)
	}
	if len(failures) > 0 {
		t.Errorf("%d of %d HVSC files failed to parse", len(failures), total)
	}
}
