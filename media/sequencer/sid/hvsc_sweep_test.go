package sid

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/hvsctest"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	chip "github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

const (
	// sweepSeconds is the tune time each tune plays, and sweepHang the
	// longest stretch without a SID write that still counts as playing.
	sweepSeconds = 60
	sweepHang    = 10

	// sweepDigi is the number of changes of the $D418 volume that make a
	// tune audible when every voice envelope stays 0: samples played
	// through the volume register. A fade takes at most 15 changes.
	sweepDigi = 1000
)

// Sweep outcomes.
const (
	outLoad   = "load error"
	outJam    = "CPU jam"
	outHang   = "hang"
	outSilent = "silent"
	outEnded  = "ended"
	outOK     = "OK"
)

type sweepRow struct {
	path    string
	subtune int      // 1-based subtune that played.
	kind    string   // Exclusive group that failing tunes are listed under.
	tags    []string // Every category the tune counts in.
	status  string
	detail  string
	slow    bool // Played, after a gap of 10 s or more without a SID write.
	digi    bool // Played, audible only through $D418 volume changes.
}

// sweepJob is one subtune of one file; subtune 0 is the start subtune.
type sweepJob struct {
	path    string
	subtune int
}

// TestHVSCRSIDSweep plays the start subtune of every RSID tune of the local
// HVSC tree for 60 s of tune time and counts the tunes that fail to load,
// jam the CPU, stop writing to the SID for 10 s, stay silent (every voice
// envelope 0 and fewer than 1000 changes of the $D418 volume) or play. A
// tune that stops writing only near the end of its Songlengths entry has
// ended, not hung; the database comes from DOCUMENTS/Songlengths.md5 of
// the tree, else the built-in one. It runs only when BEATGLOW_HVSC_DIR
// names the tree; BEATGLOW_SWEEP_OUT names a file for the list of failing
// tunes grouped by cause. Run it with -timeout 0.
func TestHVSCRSIDSweep(t *testing.T) {
	runHVSCSweep(t, "RSID")
}

// TestHVSCPSIDSweep is TestHVSCRSIDSweep for the PSID tunes. The report
// counts them by SID count, MUS, PlaySID flag, BASIC flag and video
// standard. BEATGLOW_SWEEP_SUBTUNES=N also plays the first N subtunes of
// every file (the start subtune first) instead of only the start subtune.
func TestHVSCPSIDSweep(t *testing.T) {
	runHVSCSweep(t, "PSID")
}

func runHVSCSweep(t *testing.T, magic string) {
	root := hvsctest.Dir(t)
	maxSub := 0
	if v := os.Getenv("BEATGLOW_SWEEP_SUBTUNES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("BEATGLOW_SWEEP_SUBTUNES=%q is not a positive number", v)
		}
		maxSub = n
	}
	lengths := BuiltinSongLengths()
	if fh, err := os.Open(filepath.Join(root, "DOCUMENTS", "Songlengths.md5")); err == nil {
		db, err := ParseSongLengths(fh)
		_ = fh.Close()
		if err != nil {
			t.Fatal(err)
		}
		lengths = db
	}
	var files []string
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".sid") {
			if head, err := readHead(path); err == nil && bytes.HasPrefix(head, []byte(magic)) {
				files = append(files, path)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Skipf("no %s files", magic)
	}
	var jobs []sweepJob
	for _, f := range files {
		if maxSub == 0 {
			jobs = append(jobs, sweepJob{path: f})
			continue
		}
		songs, start := 1, 1
		if data, err := os.ReadFile(f); err == nil {
			if pf, err := psid.Parse(data); err == nil {
				songs, start = pf.Songs, pf.StartSong
			}
		}
		jobs = append(jobs, sweepJob{f, start})
		for n, queued := 1, 1; n <= songs && queued < maxSub; n++ {
			if n != start {
				jobs = append(jobs, sweepJob{f, n})
				queued++
			}
		}
	}

	begin := time.Now()
	rows := make([]sweepRow, len(jobs))
	queue := make(chan int)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				rows[i] = sweepTune(jobs[i].path, jobs[i].subtune, lengths)
			}
		}()
	}
	for i := range jobs {
		queue <- i
	}
	close(queue)
	wg.Wait()

	report := sweepReport(magic, root, rows, len(files), maxSub, time.Since(begin))
	t.Log("\n" + report)
	if out := os.Getenv("BEATGLOW_SWEEP_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(report), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 4)
	_, err = f.Read(head)
	return head, err
}

// classify returns the group and the categories of a parsed header.
func classify(f *psid.File) (kind string, tags []string) {
	chips := 1 + len(f.SIDAddrs)
	switch {
	case chips >= 3:
		tags = append(tags, "3SID")
	case chips == 2:
		tags = append(tags, "2SID")
	case f.Version <= 2:
		tags = append(tags, "v1/v2 1SID")
	default:
		tags = append(tags, "v3+ 1SID")
	}
	kind = tags[0]
	if f.PlaySIDSpecific && !f.RSID {
		tags = append(tags, "PlaySID")
		kind = "PlaySID " + kind
	}
	if f.MUS {
		tags = append(tags, "MUS")
		kind = "MUS"
	}
	if f.C64BASIC {
		tags = append(tags, "BASIC")
		kind = "BASIC"
	}
	switch f.Clock {
	case psid.ClockPAL:
		tags = append(tags, "PAL")
	case psid.ClockNTSC:
		tags = append(tags, "NTSC")
	case psid.ClockPALNTSC:
		tags = append(tags, "PAL+NTSC")
	default:
		tags = append(tags, "clock?")
	}
	return kind, tags
}

// volMixer counts the changes of the $D418 volume and renders nothing.
type volMixer struct {
	vol     uint8
	changes int
}

func (v *volMixer) MixBlock(b *chip.Block, _ []int32) {
	if b.Volume != v.vol {
		v.vol = b.Volume
		v.changes++
	}
}

// sweepTune plays one tune and classifies it. lengths gives the Songlengths
// entry that tells a tune that has ended from one that hangs.
func sweepTune(path string, subtune int, lengths *SongLengths) (row sweepRow) {
	row = sweepRow{path: path, subtune: subtune, kind: "unparsed"}
	defer func() {
		if r := recover(); r != nil {
			row.status, row.detail = outJam, fmt.Sprintf("panic: %v", r)
		}
	}()
	data, err := os.ReadFile(path)
	if err != nil {
		row.status, row.detail = outLoad, err.Error()
		return
	}
	opts := []Option{WithSongLengths(lengths)}
	if f, err := psid.Parse(data); err == nil {
		row.kind, row.tags = classify(f)
		if subtune == 0 {
			row.subtune = f.StartSong
		}
	}
	if subtune != 0 {
		opts = append(opts, WithSubtune(subtune))
	}
	mod, err := Load(bytes.NewReader(data), opts...)
	if err != nil {
		row.status, row.detail = outLoad, loadCause(err)
		return
	}
	p, err := newPlayer(mod, 48000, nil)
	if err != nil {
		row.status, row.detail = outLoad, loadCause(err)
		return
	}
	// Run without audio: the chips keep their envelopes, the mixers only
	// count volume changes and the resampler is left out.
	p.skipEnd = math.MaxUint64
	vols := make([]*volMixer, len(p.chips))
	for i, c := range p.chips {
		vols[i] = &volMixer{}
		c.SetMixer(vols[i])
	}
	cpu := p.m.CPU()
	end := p.origin + uint64(sweepSeconds)*p.clock
	limit := uint64(sweepHang) * p.clock
	lastWrite, maxGap, writes, seen := p.origin, uint64(0), uint64(0), uint64(0)
	p.onWrite = func() { writes++ }
	audible := false
	for p.now < end {
		p.advance()
		if cpu.Jammed {
			row.status, row.detail = outJam, fmt.Sprintf("%s, PC $%04X op $%02X at %.2f s", pcRegion(cpu.PC), cpu.PC, p.m.RAM()[cpu.PC], float64(cpu.Cycles-p.origin)/float64(p.clock))
			return
		}
		if writes != seen {
			seen = writes
			maxGap = max(maxGap, p.now-lastWrite)
			lastWrite = p.now
		}
		for _, c := range p.chips {
			for v := range 3 {
				if c.Envelope(v) != 0 {
					audible = true
				}
			}
		}
	}
	// A hang is a gap that starts within the listed length of the tune.
	listed := end
	if mod.length > 0 {
		listed = min(end, p.origin+uint64(mod.length.Seconds()*float64(p.clock)))
	}
	volChanges := 0
	for _, v := range vols {
		volChanges += v.changes
	}
	switch {
	case lastWrite+limit <= listed:
		// The tune wrote nothing in the last 10 s. A BASIC program that has
		// ended waits at the READY prompt in the KERNAL keyboard loop.
		cause := "stuck"
		if pc := cpu.PC; pc >= 0xe5cd && pc <= 0xe5d4 {
			cause = "at the READY prompt"
		}
		row.status = outHang
		row.detail = fmt.Sprintf("%s, PC $%04X, last write at %.2f s", cause, cpu.PC, float64(lastWrite-p.origin)/float64(p.clock))
	case lastWrite+limit <= end:
		row.status = outEnded
		row.detail = fmt.Sprintf("last write at %.2f s, listed length %.2f s", float64(lastWrite-p.origin)/float64(p.clock), mod.length.Seconds())
	case !audible && volChanges < sweepDigi:
		row.detail = fmt.Sprintf("%d volume changes, %d writes", volChanges, writes)
		row.status = outSilent
	default:
		row.status = outOK
		row.slow = maxGap >= limit
		row.digi = !audible
	}
	return
}

// loadCause shortens a load error to the cause that groups tunes.
func loadCause(err error) string {
	return jamAddr.ReplaceAllString(err.Error(), "$$XXXX")
}

// jamAddr matches the address of a jammed init routine.
var jamAddr = regexp.MustCompile(`\$[0-9A-F]{4}`)

// pcRegion names the memory region of a jammed program counter.
func pcRegion(pc uint16) string {
	switch {
	case pc < 0x0200:
		return "zero/stack page"
	case pc < 0xa000:
		return "RAM $0200-$9FFF"
	case pc < 0xc000:
		return "$A000-$BFFF"
	case pc < 0xd000:
		return "$C000-$CFFF"
	case pc < 0xe000:
		return "I/O $D000-$DFFF"
	}
	return "KERNAL $E000+"
}

// tagOrder is the column order of the category table.
var tagOrder = []string{
	"v1/v2 1SID", "v3+ 1SID", "2SID", "3SID", "MUS", "PlaySID", "BASIC",
	"PAL", "NTSC", "PAL+NTSC", "clock?",
}

func sweepReport(magic, root string, rows []sweepRow, files, maxSub int, wall time.Duration) string {
	var b strings.Builder
	statuses := []string{outLoad, outJam, outHang, outSilent, outEnded, outOK}
	// counts[tag][status]; the empty tag is the overall count.
	counts := map[string]map[string]int{"": {}}
	for _, r := range rows {
		counts[""][r.status]++
		for _, t := range r.tags {
			if counts[t] == nil {
				counts[t] = map[string]int{}
			}
			counts[t][r.status]++
		}
	}
	what := "start subtunes"
	if maxSub > 0 {
		what = fmt.Sprintf("subtunes, at most %d per file", maxSub)
	}
	fmt.Fprintf(&b, "%s tunes in %s: %d files, %d %s, %.0f s each, wall time %s on %d CPUs\n\n",
		magic, root, files, len(rows), what, float64(sweepSeconds), wall.Round(time.Second), runtime.NumCPU())
	var cols []string
	for _, t := range tagOrder {
		if counts[t] != nil {
			cols = append(cols, t)
		}
	}
	fmt.Fprintf(&b, "%-12s %8s", "", "all")
	for _, c := range cols {
		fmt.Fprintf(&b, " %10s", c)
	}
	b.WriteString("\n")
	for _, s := range append(statuses, "total") {
		fmt.Fprintf(&b, "%-12s", s)
		for _, c := range append([]string{""}, cols...) {
			n := 0
			if s == "total" {
				for _, st := range statuses {
					n += counts[c][st]
				}
			} else {
				n = counts[c][s]
			}
			if c == "" {
				fmt.Fprintf(&b, " %8d", n)
			} else {
				fmt.Fprintf(&b, " %10d", n)
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\nShare of tunes that play ((OK + ended) / total):\n")
	for _, c := range append([]string{""}, cols...) {
		tot := 0
		for _, st := range statuses {
			tot += counts[c][st]
		}
		name := c
		if name == "" {
			name = "all"
		}
		if tot > 0 {
			ok := counts[c][outOK] + counts[c][outEnded]
			fmt.Fprintf(&b, "  %-12s %6.2f%%  (%d of %d)\n", name, 100*float64(ok)/float64(tot), ok, tot)
		}
	}
	slow, digi := 0, 0
	for _, r := range rows {
		if r.slow {
			slow++
		}
		if r.digi {
			digi++
		}
	}
	fmt.Fprintf(&b, "\nOK tunes that waited 10 s or more between SID writes: %d\n", slow)
	fmt.Fprintf(&b, "OK tunes audible only through $D418 volume changes: %d\n", digi)

	groups := map[string][]string{}
	var keys []string
	for _, r := range rows {
		if r.status == outOK || r.status == outEnded {
			continue
		}
		cause := r.status
		switch r.status {
		case outLoad:
			cause += ": " + r.detail
		case outHang:
			cause += ", " + strings.SplitN(r.detail, ",", 2)[0]
		case outJam:
			cause += ", " + strings.SplitN(r.detail, " at ", 2)[0]
			cause = jamPC.ReplaceAllString(cause, "")
		}
		k := r.kind + " / " + cause
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		line := strings.TrimPrefix(r.path, root+"/")
		if maxSub > 0 {
			line += fmt.Sprintf("#%d", r.subtune)
		}
		if r.detail != "" && r.status != outLoad {
			line += "  (" + r.detail + ")"
		}
		groups[k] = append(groups[k], line)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(groups[keys[i]]) != len(groups[keys[j]]) {
			return len(groups[keys[i]]) > len(groups[keys[j]])
		}
		return keys[i] < keys[j]
	})
	b.WriteString("\nFailure groups by size:\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "  %6d  %s\n", len(groups[k]), k)
	}
	for _, k := range keys {
		fmt.Fprintf(&b, "\n%s (%d)\n", k, len(groups[k]))
		for _, l := range groups[k] {
			fmt.Fprintf(&b, "  %s\n", l)
		}
	}
	return b.String()
}

// jamPC removes the program counter from a jam cause, keeping region and opcode.
var jamPC = regexp.MustCompile(`, PC \$[0-9A-F]{4}`)
