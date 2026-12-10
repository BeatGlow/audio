package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/songlengths"
)

const tuneGlob = "../../testdata/*.sid"

// scanFile scans one subtune of a PSID file and returns the result and the
// Songlengths entry (0 when there is none).
func scanFile(tb testing.TB, path string, song int) (Result, time.Duration, *psid.File) {
	tb.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		tb.Fatal(err)
	}
	f, err := psid.Parse(raw)
	if err != nil {
		tb.Fatalf("%s: %v", path, err)
	}
	if song == 0 {
		song = f.StartSong
	}
	st, err := NewTuneStepper(f, song, nil)
	if err != nil {
		tb.Skipf("%s: %v", path, err)
	}
	cfg := Config{}
	if f.Clock == psid.ClockNTSC {
		cfg.ClockHz = 1022727
	}
	res := Scan(context.Background(), st, cfg)
	var want time.Duration
	if l, ok := songlengths.Builtin().LookupFile(raw); ok && song <= len(l) {
		want = l[song-1]
	}
	return res, want, f
}

// tuneTolerance lists the tunes whose scan length must match Songlengths. The
// others are reported only: Maduplec3 repeats every 41 s but not exactly, so
// the scan finds three times that; Supernova has a 26 s intro that the
// database counts differently.
var tuneTolerance = map[string]time.Duration{
	"Advanced":                   time.Second,
	"Brubaker_intro":             time.Second,
	"Guldkornekspressen_Jingles": 500 * time.Millisecond,
	"Ninjackie":                  time.Second,
}

// TestTunes scans the test tunes and compares with the Songlengths entries.
// The scan has no ground truth: it reports how far each result is from the
// database and checks only that a found length is plausible.
func TestTunes(t *testing.T) {
	files, _ := filepath.Glob(tuneGlob)
	if len(files) == 0 {
		t.Skip("no PSID files")
	}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".sid")
		t.Run(name, func(t *testing.T) {
			if testing.Short() {
				t.Skip("scans minutes of tune time")
			}
			start := time.Now()
			res, want, _ := scanFile(t, path, 0)
			wall := time.Since(start)
			t.Logf("%s: %s length=%s intro=%s period=%s scanned=%s songlengths=%s (%.0fx realtime)",
				name, res.Kind, res.Length.Round(time.Millisecond), res.Intro.Round(time.Millisecond),
				res.Period.Round(time.Millisecond), res.Scanned.Round(time.Second), want,
				res.Scanned.Seconds()/wall.Seconds())
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if tol, ok := tuneTolerance[name]; ok {
				if res.Kind == Unknown {
					t.Fatal("no length found")
				}
				if d := res.Length - want; d < -tol || d > tol {
					t.Errorf("length %s, Songlengths %s, tolerance %s", res.Length, want, tol)
				}
			}
			if res.Kind != Unknown && res.Length < time.Second {
				t.Errorf("length %s is implausibly short", res.Length)
			}
		})
	}
}
