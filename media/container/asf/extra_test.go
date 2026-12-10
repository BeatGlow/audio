package asf_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/asf"
)

// TestExtraFiles runs the seek comparison over the .wma files of the
// directory named by ASF_EXTRA_DIR, such as longer files made with another
// encoder. It skips when the variable is unset.
func TestExtraFiles(t *testing.T) {
	dir := os.Getenv("ASF_EXTRA_DIR")
	if dir == "" {
		t.Skip("ASF_EXTRA_DIR is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.wma"))
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for _, spacing := range []int64{1, 1 << 14} {
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			t.Run(filepath.Base(f), func(t *testing.T) {
				defer asf.SetSpacing(spacing)()
				known := checkSeeks[float32](t, data)
				d := newDemuxer(t, data, media.DemuxOptions{})
				n, _ := asf.Checkpoints(d)
				t.Logf("spacing %d: length known %v, %d checkpoints", spacing, known, n)
			})
		}
	}
}
