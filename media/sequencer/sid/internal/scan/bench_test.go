package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
)

// benchLimit is the tune time each benchmark iteration scans at most.
const benchLimit = DefaultLimit

// BenchmarkScanTune runs the whole scan (machine, silence and loop) on the
// test tunes and reports the speed in tune seconds per wall second. The scan
// stops early when it finds a result, so the metric counts the tune time that
// was actually scanned.
func BenchmarkScanTune(b *testing.B) {
	files, _ := filepath.Glob(tuneGlob)
	if len(files) == 0 {
		b.Skip("no PSID files")
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		f, err := psid.Parse(raw)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(strings.TrimSuffix(filepath.Base(path), ".sid"), func(b *testing.B) {
			var scanned time.Duration
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				st, err := NewTuneStepper(f, f.StartSong, nil)
				if err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				scanned += Scan(context.Background(), st, Config{Limit: benchLimit}).Scanned
			}
			b.ReportMetric(scanned.Seconds()/b.Elapsed().Seconds(), "tune-s/s")
		})
	}
}

// BenchmarkScanNoResult scans the whole limit of a tune that never repeats and
// is never silent, the slowest case for the detectors. The writes are cheap
// to produce, so the number is the cost of silence and loop detection.
func BenchmarkScanNoResult(b *testing.B) {
	var scanned time.Duration
	for i := 0; i < b.N; i++ {
		st := &funcStepper{f: func(n int) []Write {
			if n == 0 {
				return note(0)
			}
			return noise(n)
		}}
		scanned += Scan(context.Background(), st, Config{Limit: benchLimit}).Scanned
	}
	b.ReportMetric(scanned.Seconds()/b.Elapsed().Seconds(), "tune-s/s")
}

// BenchmarkScanSparse is BenchmarkScanNoResult for a player that writes in
// one frame of four, so most slices hash alike. Real tunes look like this and
// it is the slowest case for a detector that compares every period.
func BenchmarkScanSparse(b *testing.B) {
	var scanned time.Duration
	for i := 0; i < b.N; i++ {
		st := &funcStepper{f: func(n int) []Write {
			if n == 0 {
				return note(0)
			}
			if n%4 == 0 {
				return noise(n)
			}
			return nil
		}}
		scanned += Scan(context.Background(), st, Config{Limit: benchLimit}).Scanned
	}
	b.ReportMetric(scanned.Seconds()/b.Elapsed().Seconds(), "tune-s/s")
}

// BenchmarkStepper is the machine alone: the stepper of the first test tune.
func BenchmarkStepper(b *testing.B) {
	files, _ := filepath.Glob(tuneGlob)
	if len(files) == 0 {
		b.Skip("no PSID files")
	}
	raw, _ := os.ReadFile(files[0])
	f, err := psid.Parse(raw)
	if err != nil {
		b.Fatal(err)
	}
	st, err := NewTuneStepper(f, f.StartSong, nil)
	if err != nil {
		b.Fatal(err)
	}
	var buf []Write
	var cycles uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var c uint64
		buf, c, _ = st.Step(buf[:0])
		cycles += c
	}
	b.ReportMetric(float64(cycles)/985248/b.Elapsed().Seconds(), "tune-s/s")
}
