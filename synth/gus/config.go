package gus

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// Limits of a configuration, against hostile files.
const (
	maxConfigBytes      = 1 << 20
	maxSourceDepth      = 8
	maxConfigFiles      = 64
	maxConfigLines      = 1 << 16
	defaultTotalBytes   = 512 << 20
	defaultConfigRegion = 1 << 16
	maxProblems         = 32
)

// ConfigOptions limits and directs [LoadConfigWithOptions].
type ConfigOptions struct {
	// Root resolves names and directories that are absolute: the leading
	// slash is removed and the rest is looked up in Root. When nil the
	// file system of the configuration is used, so an absolute name must
	// then exist below its root.
	Root fs.FS
	// MaxBytes caps the decoded samples of all patches together, 4 bytes
	// per frame, so the samples of the bank take at most this much. Zero
	// means 512 MiB.
	MaxBytes int
	// MaxRegions caps the regions of the bank. Zero means 65536.
	MaxRegions int
}

// ConfigInfo describes a loaded configuration.
type ConfigInfo struct {
	Files   int // configuration files read, with the sources.
	Patches int // distinct patch files loaded.
	Presets int
	Regions int
	Samples int

	// Directives and Options count the lines and options that are not
	// supported, by name, as written in lower case.
	Directives map[string]int
	Options    map[string]int

	Missing int // patch files that were not found; their programs are empty.
	Invalid int // patch files that failed to load.
	// AmpClamped counts amp options above 100, which would need more gain
	// than a region can carry; they play at unity.
	AmpClamped int

	// The sums of the patch counters of the same name.
	Bidirectional, Backward, ClampedRelease int

	// Problems holds the first messages about skipped lines and files.
	Problems []string
}

// LoadConfig reads a TiMidity style configuration file from fsys and the
// patch files it names, and returns the bank. See [LoadConfigWithOptions].
func LoadConfig(fsys fs.FS, name string) (*synth.Wavetable, error) {
	wt, _, err := LoadConfigWithOptions(fsys, name, ConfigOptions{})
	return wt, err
}

// LoadConfigWithOptions reads a configuration and describes it.
//
// The syntax follows the timidity.cfg manual page. Comments run from '#' to
// the end of the line. These lines are supported:
//
//	dir path        adds a directory to the patch search path
//	source file     reads another configuration file (8 levels deep)
//	bank N          the following programs are in melodic bank N, 0 to 127
//	drumset N       the following numbers are keys of drum set N, 0 to 127
//	N file [opts]   program N of the bank, or key N of the drum set
//
// A patch name is looked up with and without the extension ".pat" in the
// directories in the order they were given, then in the directory of the
// configuration file that names it and the root of fsys. A relative dir is
// relative to the directory of the file that holds it. An absolute name or directory is
// looked up in [ConfigOptions.Root]. File names cannot contain spaces. A
// name or directory that leaves its file system with ".." is not found.
// Melodic programs go to [synth.Preset] values of the bank number, drum
// sets to [synth.DrumBank] with the set number as program. Lines for the
// same program or key replace earlier ones. Programs before any bank line
// are in bank 0.
//
// The options are:
//
//	amp=N       percent of the volume, 100 is the patch as it is; above
//	            100 is clamped (reported)
//	note=N      the key the patch plays at; for a drum key, the sample that
//	            contains it plays at that pitch. Without it a drum plays at
//	            the recorded pitch of the patch, whatever the key
//	pan=P       left, right, center or -100 to 100
//	keep=loop   a drum keeps its loops (comma separated: loop,env)
//	keep=env    a drum keeps its envelope
//	strip=loop  removes the loops, strip=env the envelope, strip=tail the
//	            data after the loop end
//
// Drums have loops and envelopes removed unless kept. All other directives
// and options are counted in [ConfigInfo.Directives] and
// [ConfigInfo.Options] and have no effect. A patch file that is missing or
// invalid leaves its program out and is counted; the bank fails with
// [ErrFormat] only when the configuration breaks a limit or defines no
// program at all.
func LoadConfigWithOptions(fsys fs.FS, name string, opts ConfigOptions) (*synth.Wavetable, ConfigInfo, error) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultTotalBytes
	}
	if opts.MaxRegions <= 0 {
		opts.MaxRegions = defaultConfigRegion
	}
	root := opts.Root
	if root == nil {
		root = fsys
	}
	l := &loader{
		fs: [2]fs.FS{fsys, root}, opts: opts, budget: opts.MaxBytes,
		cache:   make(map[string]*loaded),
		presets: make(map[uint32]*synth.Preset),
		wt:      &synth.Wavetable{Name: strings.TrimSuffix(path.Base(name), path.Ext(name))},
	}
	l.info.Directives = make(map[string]int)
	l.info.Options = make(map[string]int)
	if err := l.source(name, place{inConfig, "."}, 0); err != nil {
		return nil, l.info, err
	}
	if len(l.presets) == 0 {
		return nil, l.info, errf("configuration defines no program")
	}
	for _, p := range l.presets {
		l.wt.Presets = append(l.wt.Presets, *p)
	}
	sort.Slice(l.wt.Presets, func(i, j int) bool {
		a, b := l.wt.Presets[i], l.wt.Presets[j]
		if a.Bank != b.Bank {
			return a.Bank < b.Bank
		}
		return a.Program < b.Program
	})
	l.info.Presets, l.info.Regions, l.info.Samples = len(l.wt.Presets), l.regions, len(l.wt.Samples)
	return l.wt, l.info, nil
}

// Indexes of loader.fs.
const (
	inConfig = iota
	inRoot
)

// place is a directory in one of the two file systems.
type place struct {
	fs  int
	dir string
}

// loaded is a patch in the bank: its samples start at base.
type loaded struct {
	patch *Patch
	base  int
}

type loader struct {
	fs      [2]fs.FS
	opts    ConfigOptions
	info    ConfigInfo
	dirs    []place
	bank    int
	drum    bool
	cache   map[string]*loaded
	presets map[uint32]*synth.Preset
	wt      *synth.Wavetable
	budget  int
	regions int
	lines   int
}

func (l *loader) problem(format string, args ...any) {
	if len(l.info.Problems) < maxProblems {
		l.info.Problems = append(l.info.Problems, fmt.Sprintf(format, args...))
	}
}

// source reads a configuration file; here is the directory of the file that
// names it, in its own file system.
func (l *loader) source(name string, here place, depth int) error {
	if l.info.Files >= maxConfigFiles {
		return errf("more than %d configuration files", maxConfigFiles)
	}
	candidates := []place{here, {inConfig, "."}}
	if strings.HasPrefix(name, "/") {
		candidates = []place{{inRoot, "."}}
	}
	var data []byte
	var found place
	var readErr error
	for _, c := range candidates {
		p := path.Join(c.dir, strings.TrimLeft(name, "/"))
		if !fs.ValidPath(p) {
			continue
		}
		f, err := l.fs[c.fs].Open(p)
		if err != nil {
			continue
		}
		d, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
		_ = f.Close()
		if err != nil {
			readErr = err
			continue
		}
		data, found = d, place{c.fs, path.Dir(p)}
		break
	}
	if data == nil {
		if depth == 0 {
			if readErr != nil {
				return fmt.Errorf("gus: configuration %q: %w", name, readErr)
			}
			return fmt.Errorf("gus: configuration %q: %w", name, fs.ErrNotExist)
		}
		if readErr != nil {
			l.problem("source %s: %v", name, readErr)
		} else {
			l.problem("source %s: not found", name)
		}
		return nil
	}
	if len(data) > maxConfigBytes {
		return errf("configuration %s is larger than %d bytes", name, maxConfigBytes)
	}
	l.info.Files++
	for _, line := range strings.Split(string(data), "\n") {
		if l.lines++; l.lines > maxConfigLines {
			return errf("more than %d configuration lines", maxConfigLines)
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if err := l.line(fields, found, depth); err != nil {
			return err
		}
	}
	return nil
}

func (l *loader) line(fields []string, here place, depth int) error {
	kw := strings.ToLower(fields[0])
	if n, err := strconv.Atoi(kw); err == nil {
		return l.program(n, fields[1:], here)
	}
	arg := ""
	if len(fields) > 1 {
		arg = strings.Join(fields[1:], " ")
	}
	switch kw {
	case "dir":
		if arg == "" {
			l.problem("dir without a directory")
			return nil
		}
		l.addDir(arg, here)
	case "source":
		if arg == "" {
			l.problem("source without a file")
			return nil
		}
		if depth >= maxSourceDepth {
			l.problem("source %s: more than %d levels deep", arg, maxSourceDepth)
			return nil
		}
		return l.source(arg, here, depth+1)
	case "bank", "drumset":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || n > 127 {
			l.problem("%s %q: not a number from 0 to 127", kw, arg)
			return nil
		}
		l.bank, l.drum = n, kw == "drumset"
	default:
		l.info.Directives[kw]++
	}
	return nil
}

func (l *loader) addDir(d string, here place) {
	if strings.HasPrefix(d, "/") {
		p := path.Clean(strings.TrimLeft(d, "/"))
		if !fs.ValidPath(p) {
			l.problem("dir %s: not usable", d)
			return
		}
		l.dirs = append(l.dirs, place{inRoot, p})
		return
	}
	p := path.Join(here.dir, d)
	if !fs.ValidPath(p) {
		l.problem("dir %s: leaves the file system", d)
		return
	}
	l.dirs = append(l.dirs, place{here.fs, p})
}

// instOptions are the options of a program line.
type instOptions struct {
	amp                 float64
	note                int
	pan                 *float64
	keepLoop, keepEnv   bool
	stripLoop, stripEnv bool
	stripTail           bool
}

func (l *loader) parseOptions(fields []string) instOptions {
	o := instOptions{amp: 100, note: -1}
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		k = strings.ToLower(k)
		if !ok {
			l.info.Options[k]++
			continue
		}
		switch k {
		case "amp":
			a, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
			if err != nil || a <= 0 || math.IsInf(a, 0) {
				l.problem("amp=%s: not a positive number", v)
				continue
			}
			o.amp = a
		case "note":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 127 {
				l.problem("note=%s: not a number from 0 to 127", v)
				continue
			}
			o.note = n
		case "pan":
			var p float64
			switch strings.ToLower(v) {
			case "left":
				p = -1
			case "right":
				p = 1
			case "center", "centre":
			default:
				n, err := strconv.Atoi(v)
				if err != nil || n < -100 || n > 100 {
					l.problem("pan=%s: not left, right, center or -100 to 100", v)
					continue
				}
				p = float64(n) / 100
			}
			o.pan = &p
		case "keep", "strip":
			for _, w := range strings.Split(strings.ToLower(v), ",") {
				switch {
				case k == "keep" && w == "loop":
					o.keepLoop = true
				case k == "keep" && (w == "env" || w == "envelope"):
					o.keepEnv = true
				case k == "strip" && w == "loop":
					o.stripLoop = true
				case k == "strip" && (w == "env" || w == "envelope"):
					o.stripEnv = true
				case k == "strip" && w == "tail":
					o.stripTail = true
				default:
					l.info.Options[k+"="+w]++
				}
			}
		default:
			l.info.Options[k]++
		}
	}
	return o
}

// program handles a line that starts with a number.
func (l *loader) program(n int, rest []string, here place) error {
	if len(rest) == 0 {
		l.problem("%d without a patch file", n)
		return nil
	}
	if n < 0 || n > 127 {
		l.problem("%d: not a program or key from 0 to 127", n)
		return nil
	}
	name := rest[0]
	if strings.HasPrefix(name, "%") {
		l.info.Directives[strings.ToLower(name)]++
		return nil
	}
	o := l.parseOptions(rest[1:])
	ld, err := l.find(name, here)
	if err != nil {
		return err
	}
	if ld == nil {
		return nil
	}
	ro := regionOptions{pan: o.pan, stripTail: o.stripTail}
	switch {
	case o.amp > 100:
		l.info.AmpClamped++
	case o.amp < 100:
		ro.attenuation = -20 * math.Log10(o.amp/100)
	}
	ro.stripLoop = o.stripLoop || (l.drum && !o.keepLoop)
	ro.stripEnv = o.stripEnv || (l.drum && !o.keepEnv)

	p := ld.patch
	var regions []synth.Region
	if l.drum {
		sel := o.note
		if sel < 0 {
			sel = int(p.waves[0].rootKey)
			ro.recorded = true
		}
		ro.fixedKey, ro.hasFixedKey = sel, true
		regions = append(regions, p.region(p.owner[sel], uint8(n), uint8(n), ro))
	} else {
		for _, r := range p.runs {
			regions = append(regions, p.region(r.wave, r.lo, r.hi, ro))
		}
	}
	if l.regions += len(regions); l.regions > l.opts.MaxRegions {
		return errf("more than %d regions", l.opts.MaxRegions)
	}
	for i := range regions {
		regions[i].Sample += ld.base
	}

	bank, program := uint16(l.bank), uint8(n)
	if l.drum {
		bank, program = synth.DrumBank, uint8(l.bank)
	}
	key := uint32(bank)<<8 | uint32(program)
	pre := l.presets[key]
	if pre == nil {
		pre = &synth.Preset{Bank: bank, Program: program, Name: p.Name}
		if l.drum {
			pre.Name = fmt.Sprintf("Drumset %d", l.bank)
		}
		l.presets[key] = pre
	}
	if l.drum {
		kept := pre.Regions[:0]
		for _, r := range pre.Regions {
			if r.KeyLo != uint8(n) || r.KeyHi != uint8(n) {
				kept = append(kept, r)
			}
		}
		pre.Regions = append(kept, regions...)
	} else {
		pre.Name, pre.Regions = p.Name, regions
		if pre.Name == "" {
			pre.Name = strings.TrimSuffix(path.Base(name), path.Ext(name))
		}
	}
	return nil
}

// find loads the patch name, once. It returns nil when the patch is
// missing or invalid, after counting it. here is the directory of the
// configuration file that names it.
func (l *loader) find(name string, here place) (*loaded, error) {
	var names []string
	if strings.EqualFold(path.Ext(name), ".pat") {
		names = []string{name}
	} else {
		names = []string{name, name + ".pat"}
	}
	var bases []place
	if strings.HasPrefix(name, "/") {
		bases = []place{{inRoot, ""}}
	} else {
		bases = append(append(bases, l.dirs...), here, place{inConfig, "."})
	}
	for _, b := range bases {
		for _, nm := range names {
			full := nm
			if b.dir != "" {
				full = path.Join(b.dir, nm)
			}
			if ld, ok, err := l.load(b.fs, full); ok || err != nil {
				return ld, err
			}
		}
	}
	l.info.Missing++
	l.problem("%s: not found", name)
	return nil, nil
}

// load reads the patch file p of a file system. ok is false when the file
// does not exist.
func (l *loader) load(which int, p string) (ld *loaded, ok bool, err error) {
	key := strconv.Itoa(which) + ":" + p
	if ld, ok := l.cache[key]; ok {
		return ld, true, nil
	}
	if strings.HasPrefix(p, "/") {
		p = strings.TrimLeft(p, "/")
	}
	p = path.Clean(p)
	if !fs.ValidPath(p) {
		return nil, false, nil
	}
	f, err := l.fs[which].Open(p)
	if err != nil {
		return nil, false, nil
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || st.IsDir() {
		return nil, false, nil
	}
	patch, err := LoadPatchWithOptions(f, LoadOptions{MaxBytes: min(defaultMaxBytes, max(l.budget, 1))})
	if err != nil {
		if !errors.Is(err, ErrFormat) {
			return nil, true, err
		}
		l.info.Invalid++
		l.problem("%s: %v", p, err)
		l.cache[key] = nil
		return nil, true, nil
	}
	l.budget -= patch.Info.DecodedBytes
	l.info.Patches++
	l.info.Bidirectional += patch.Info.Bidirectional
	l.info.Backward += patch.Info.Backward
	l.info.ClampedRelease += patch.Info.ClampedRelease
	ld = &loaded{patch: patch, base: len(l.wt.Samples)}
	l.wt.Samples = append(l.wt.Samples, patch.Samples...)
	l.cache[key] = ld
	return ld, true, nil
}
