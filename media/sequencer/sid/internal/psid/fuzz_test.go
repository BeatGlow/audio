package psid

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzParse checks that Parse never panics and that a successful parse
// yields a body that fits in memory and subtunes that all have a timing.
func FuzzParse(f *testing.F) {
	paths, _ := filepath.Glob(filepath.Join(fixtureDir, "*.sid"))
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			f.Add(b)
		}
	}
	f.Add(header("PSID", 1, nil, data...))
	f.Add(header("RSID", 4, nil, rsidData...))
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := Parse(b)
		if err != nil {
			return
		}
		if len(file.Body) == 0 || len(file.Body) > 0x10000 {
			t.Fatalf("body length %d out of range", len(file.Body))
		}
		if int(file.LoadAddress)+len(file.Body) > 0x10000 {
			t.Fatalf("body at $%04X with %d bytes runs past $FFFF", file.LoadAddress, len(file.Body))
		}
		for n := 1; n <= file.Songs; n++ {
			if _, err := file.Timing(n); err != nil {
				t.Fatalf("Timing(%d): %v", n, err)
			}
		}
	})
}
