package scan

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/songlengths"
)

type hvscRow struct {
	path string
	res  Result
	want time.Duration
	skip string
	wall time.Duration
}

// agrees reports whether a scan length is within the tolerance of the
// Songlengths entry: 2 s or 5 %, whichever is larger.
func agrees(got, want time.Duration) bool {
	tol := max(2*time.Second, want/20)
	d := got - want
	return d >= -tol && d <= tol
}

// TestHVSCSample scans the start subtune of a sample of the local HVSC tree
// and reports how often the scan length agrees with Songlengths. It runs only
// when BEATGLOW_HVSC_DIR names the tree; BEATGLOW_HVSC_SAMPLE sets the number
// of files (default 100).
func TestHVSCSample(t *testing.T) {
	root := hvsctest.Dir(t)
	sample := 100
	if s, err := strconv.Atoi(os.Getenv("BEATGLOW_HVSC_SAMPLE")); err == nil && s > 0 {
		sample = s
	}
	var all []string
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".sid") {
			all = append(all, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(all)
	if len(all) == 0 {
		t.Skip("no .sid files")
	}
	step := max(1, len(all)/sample)
	var files []string
	for i := 0; i < len(all); i += step {
		files = append(files, all[i])
	}

	rows := make([]hvscRow, len(files))
	var wg sync.WaitGroup
	jobs := make(chan int)
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				rows[i] = scanHVSC(files[i], root)
			}
		}()
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	var n, skipped, noEntry, silence, loop, unknown, agreeAll, agreeSilence, agreeLoop, agreeFull int
	var tune, wall time.Duration
	for _, r := range rows {
		if r.skip != "" {
			skipped++
			t.Logf("skip %s: %s", r.path, r.skip)
			continue
		}
		wall += r.wall
		tune += r.res.Scanned
		if r.want == 0 {
			noEntry++
			continue
		}
		n++
		ok := r.res.Kind != Unknown && agrees(r.res.Length, r.want)
		switch r.res.Kind {
		case Silence:
			silence++
			if ok {
				agreeSilence++
			}
		case Loop:
			loop++
			if ok {
				agreeLoop++
			}
		default:
			unknown++
		}
		if ok {
			agreeAll++
		}
		if ok || r.res.Kind == Loop && agrees(r.res.Intro+r.res.Period, r.want) {
			agreeFull++
		}
		t.Logf("%-60s %-7s scan=%-10s songlengths=%-10s ok=%v", r.path, r.res.Kind,
			r.res.Length.Round(time.Millisecond), r.want, ok)
	}
	pct := func(a, b int) float64 { return 100 * float64(a) / math.Max(1, float64(b)) }
	t.Logf("files %d (every %dth of %d), skipped %d, without Songlengths entry %d, compared %d",
		len(files), step, len(all), skipped, noEntry, n)
	t.Logf("silence %d (%.0f%% agree), loop %d (%.0f%% agree), unknown %d", silence, pct(agreeSilence, silence),
		loop, pct(agreeLoop, loop), unknown)
	t.Logf("agreement over all compared tunes: %d of %d (%.1f%%), within 2 s or 5%%", agreeAll, n, pct(agreeAll, n))
	t.Logf("agreement counting a loop as intro plus period too: %d of %d (%.1f%%)", agreeFull, n, pct(agreeFull, n))
	t.Logf("scanned %s of tune time in %s of CPU time (%.0fx realtime per core)", tune.Round(time.Second),
		wall.Round(time.Second), tune.Seconds()/wall.Seconds())
}

func scanHVSC(path, root string) hvscRow {
	rel, _ := filepath.Rel(root, path)
	row := hvscRow{path: rel}
	raw, err := os.ReadFile(path)
	if err != nil {
		row.skip = err.Error()
		return row
	}
	f, err := psid.Parse(raw)
	if err != nil {
		row.skip = err.Error()
		return row
	}
	if f.RSID || f.PlayAddress == 0 || f.MUS {
		row.skip = "RSID, MUS or no play address"
		return row
	}
	st, err := NewTuneStepper(f, f.StartSong, nil)
	if err != nil {
		row.skip = err.Error()
		return row
	}
	if l, ok := songlengths.Builtin().LookupFile(raw); ok && f.StartSong <= len(l) {
		row.want = l[f.StartSong-1]
	}
	cfg := Config{}
	if f.Clock == psid.ClockNTSC {
		cfg.ClockHz = 1022727
	}
	start := time.Now()
	row.res = Scan(context.Background(), st, cfg)
	row.wall = time.Since(start)
	if row.res.Err != nil {
		row.skip = fmt.Sprint(row.res.Err)
	}
	return row
}
