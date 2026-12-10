package gus

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio/synth"
)

// sineWave is a looping 16 bit sine of 441 Hz recorded at 44100 Hz, with
// the root frequency of its own pitch, covering every key.
func sineWave() tWave {
	w := newWave(sine16(4410, 100))
	w.root = 441000
	w.modes = mode16Bit | modeLoop
	w.loopStart, w.loopEnd = 2*1000, 2*3000
	return w
}

// patchFile is a MapFS file of a one wave patch.
func patchFile(w tWave, name string) *fstest.MapFile {
	return &fstest.MapFile{Data: tPatch{name: name, waves: []tWave{w}}.bytes()}
}

func loadCfg(t *testing.T, fsys fs.FS, opts ConfigOptions) (*synth.Wavetable, ConfigInfo) {
	t.Helper()
	wt, info, err := LoadConfigWithOptions(fsys, "timidity.cfg", opts)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	return wt, info
}

func findPreset(t *testing.T, wt *synth.Wavetable, bank uint16, program uint8) *synth.Preset {
	t.Helper()
	for i := range wt.Presets {
		if p := &wt.Presets[i]; p.Bank == bank && p.Program == program {
			return p
		}
	}
	t.Fatalf("no preset at bank %d program %d in %+v", bank, program, wt.Presets)
	return nil
}

func TestConfigBanksAndPrograms(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte(`# a comment
dir pats
dir more/stuff   # trailing comment

0 sine.pat
source extra.cfg
bank 2
5 other
drumset 3
36 kick.pat
`)},
		"extra.cfg":            {Data: []byte("1 sine\nbank 1\n7 sine.pat\n")},
		"pats/sine.pat":        patchFile(sineWave(), "Sine"),
		"more/stuff/other.pat": patchFile(sineWave(), ""),
		"kick.pat":             patchFile(sineWave(), "Kick"),
	}
	wt, info := loadCfg(t, fsys, ConfigOptions{})
	if wt.Name != "timidity" {
		t.Errorf("Name = %q", wt.Name)
	}
	type key struct {
		bank uint16
		prog uint8
	}
	var got []key
	for _, p := range wt.Presets {
		got = append(got, key{p.Bank, p.Program})
	}
	want := []key{{0, 0}, {0, 1}, {1, 7}, {2, 5}, {synth.DrumBank, 3}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("presets %v, want %v", got, want)
	}
	if p := findPreset(t, wt, 0, 0); p.Name != "Sine" {
		t.Errorf("name %q", p.Name)
	}
	if p := findPreset(t, wt, 2, 5); p.Name != "other" {
		t.Errorf("a patch without a name is named by its file: %q", p.Name)
	}
	if p := findPreset(t, wt, synth.DrumBank, 3); p.Name != "Drumset 3" {
		t.Errorf("drum name %q", p.Name)
	}
	// The three distinct patch files load once each, and share samples.
	if info.Files != 2 || info.Patches != 3 || len(wt.Samples) != 3 || info.Presets != 5 {
		t.Errorf("info %+v, %d samples", info, len(wt.Samples))
	}
	a, b := findPreset(t, wt, 0, 0), findPreset(t, wt, 0, 1)
	if a.Regions[0].Sample != b.Regions[0].Sample {
		t.Errorf("one patch has two samples: %d and %d", a.Regions[0].Sample, b.Regions[0].Sample)
	}
	checkBank(t, wt)
}

// checkBank verifies every region of a wavetable.
func checkBank(t *testing.T, wt *synth.Wavetable) {
	t.Helper()
	for _, p := range wt.Presets {
		checkRegions(t, p.Regions, wt.Samples)
	}
}

func TestConfigPatchLookup(t *testing.T) {
	cfg := func(s string) fstest.MapFS {
		return fstest.MapFS{
			"timidity.cfg": {Data: []byte(s)},
			"a/x.pat":      patchFile(sineWave(), "A"),
			"b/x.pat":      patchFile(sineWave(), "B"),
			"b/y":          patchFile(sineWave(), "Y"),
			"sub/cfg.cfg":  {Data: []byte("0 loc\n")},
			"sub/loc.pat":  patchFile(sineWave(), "Local"),
		}
	}
	name := func(t *testing.T, fsys fs.FS, root fs.FS) string {
		t.Helper()
		wt, _, err := LoadConfigWithOptions(fsys, "timidity.cfg", ConfigOptions{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		return findPreset(t, wt, 0, 0).Name
	}
	t.Run("directories in order", func(t *testing.T) {
		if got := name(t, cfg("dir b\ndir a\n0 x\n"), nil); got != "B" {
			t.Errorf("got %q, want B", got)
		}
		if got := name(t, cfg("dir a\ndir b\n0 x.pat\n"), nil); got != "A" {
			t.Errorf("got %q, want A", got)
		}
	})
	t.Run("name without extension is tried as it is", func(t *testing.T) {
		if got := name(t, cfg("dir b\n0 y\n"), nil); got != "Y" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("the extension is case insensitive", func(t *testing.T) {
		fsys := cfg("dir a\n0 x.PAT\n")
		fsys["a/x.PAT"] = fsys["a/x.pat"]
		if got := name(t, fsys, nil); got != "A" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("the directory of the configuration", func(t *testing.T) {
		if got := name(t, cfg("source sub/cfg.cfg\n"), nil); got != "Local" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("absolute directories use the root", func(t *testing.T) {
		root := fstest.MapFS{"usr/share/pats/x.pat": patchFile(sineWave(), "Abs")}
		if got := name(t, cfg("dir /usr/share/pats\n0 x\n"), root); got != "Abs" {
			t.Errorf("got %q", got)
		}
		if got := name(t, cfg("0 /usr/share/pats/x.pat\n"), root); got != "Abs" {
			t.Errorf("absolute name: got %q", got)
		}
	})
	t.Run("absolute names without a root look in the file system", func(t *testing.T) {
		fsys := cfg("dir /a\n0 x\n")
		if got := name(t, fsys, nil); got != "A" {
			t.Errorf("got %q", got)
		}
	})
}

func TestConfigMissingAndInvalidPatches(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("0 ok.pat\n1 missing.pat\n2 bad.pat\n3 ../escape.pat\n4 /abs/none.pat\n5 dir.pat\n")},
		"ok.pat":       patchFile(sineWave(), "Ok"),
		"bad.pat":      {Data: []byte("not a patch")},
		"dir.pat/x":    {Data: []byte{1}},
	}
	wt, info := loadCfg(t, fsys, ConfigOptions{})
	if len(wt.Presets) != 1 || info.Missing != 4 || info.Invalid != 1 {
		t.Errorf("presets %d, info %+v", len(wt.Presets), info)
	}
	if len(info.Problems) != 5 {
		t.Errorf("problems %q", info.Problems)
	}
}

func TestConfigErrors(t *testing.T) {
	t.Run("missing configuration", func(t *testing.T) {
		_, err := LoadConfig(fstest.MapFS{}, "timidity.cfg")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("error %v", err)
		}
	})
	t.Run("no program", func(t *testing.T) {
		for _, cfg := range []string{"", "# nothing\ndir x\nbank 1\n", "0 missing.pat\n"} {
			_, err := LoadConfig(fstest.MapFS{"timidity.cfg": {Data: []byte(cfg)}}, "timidity.cfg")
			if !errors.Is(err, ErrFormat) {
				t.Errorf("config %q: error %v, want ErrFormat", cfg, err)
			}
		}
	})
}

func TestConfigDrumSets(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte(`drumset 0
36 kick.pat
37 kick.pat note=81
38 snare.pat note=57
drumset 1
36 kick.pat amp=50
`)},
		"kick.pat":  patchFile(sineWave(), "Kick"),
		"snare.pat": patchFile(sineWave(), "Snare"),
	}
	wt, _ := loadCfg(t, fsys, ConfigOptions{})
	set := findPreset(t, wt, synth.DrumBank, 0)
	if len(set.Regions) != 3 {
		t.Fatalf("regions %d", len(set.Regions))
	}
	for i, tc := range []struct {
		key   uint8
		fixed int
	}{{36, 69}, {37, 81}, {38, 57}} {
		r := set.Regions[i]
		if r.KeyLo != tc.key || r.KeyHi != tc.key || r.FixedKey != tc.fixed {
			t.Errorf("region %d: keys %d-%d fixed %d, want key %d fixed %d", i, r.KeyLo, r.KeyHi, r.FixedKey, tc.key, tc.fixed)
		}
		if r.Loop != synth.RegionLoopNone {
			t.Errorf("region %d keeps its loop", i)
		}
	}
	if other := findPreset(t, wt, synth.DrumBank, 1); other.Regions[0].Attenuation < 5.9 {
		t.Errorf("amp=50 in the second set: %+v", other.Regions[0])
	}
	checkBank(t, wt)

	// Pitch: key 36 plays the recording at its root, whatever the key;
	// note=81 plays the patch as key 81, an octave and a half above.
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(9, 36)})[2000:]); math.Abs(f-440) > 1 {
		t.Errorf("kick frequency %v", f)
	}
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(9, 37)})[2000:]); math.Abs(f-880) > 1.5 {
		t.Errorf("note=81 frequency %v", f)
	}
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(9, 38)})[2000:]); math.Abs(f-220) > 1 {
		t.Errorf("note=57 frequency %v", f)
	}
}

func TestConfigDrumNoteSelectsSample(t *testing.T) {
	lo, hi := sineWave(), newWave(sine16(4410, 50))
	lo.high, hi.low, hi.root = keyHzMilli(70), keyHzMilli(70)+1000, 882000
	patch := &fstest.MapFile{Data: tPatch{waves: []tWave{lo, hi}}.bytes()}
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("drumset 0\n40 p.pat note=60\n41 p.pat note=90\n")},
		"p.pat":        patch,
	}
	wt, _ := loadCfg(t, fsys, ConfigOptions{})
	set := findPreset(t, wt, synth.DrumBank, 0)
	if set.Regions[0].Sample == set.Regions[1].Sample {
		t.Errorf("note=60 and note=90 chose the same sample %d", set.Regions[0].Sample)
	}
}

func TestConfigOptions(t *testing.T) {
	wave := sineWave()
	wave.modes |= modeEnvelope | modeSustain
	wave.rates = [6]byte{63, 63, 63, 0x80 | 13, 63, 63}
	wave.offsets = [6]byte{255, 200, 150, 100, 50, 0}
	files := func(cfg string) fstest.MapFS {
		return fstest.MapFS{"timidity.cfg": {Data: []byte(cfg)}, "p.pat": patchFile(wave, "P")}
	}
	region := func(t *testing.T, cfg string, bank uint16, prog uint8) (synth.Region, ConfigInfo) {
		t.Helper()
		wt, info := loadCfg(t, files(cfg), ConfigOptions{})
		return findPreset(t, wt, bank, prog).Regions[0], info
	}
	t.Run("defaults keep the loop and envelope", func(t *testing.T) {
		r, _ := region(t, "0 p.pat\n", 0, 0)
		if r.Loop != synth.RegionLoopContinuous || r.VolumeEnvelope.Sustain == 0 {
			t.Errorf("region %+v", r)
		}
	})
	t.Run("amp", func(t *testing.T) {
		r, _ := region(t, "0 p.pat amp=50\n", 0, 0)
		near(t, "attenuation", r.Attenuation, 20*math.Log10(2), 1e-9)
		r, _ = region(t, "0 p.pat amp=25%\n", 0, 0)
		near(t, "attenuation", r.Attenuation, 20*math.Log10(4), 1e-9)
		r, info := region(t, "0 p.pat amp=250\n", 0, 0)
		if r.Attenuation != 0 || info.AmpClamped != 1 {
			t.Errorf("amp=250: attenuation %v, %+v", r.Attenuation, info)
		}
	})
	t.Run("pan", func(t *testing.T) {
		for opt, want := range map[string]float64{"left": -1, "right": 1, "center": 0, "50": 0.5, "-100": -1} {
			r, _ := region(t, "0 p.pat pan="+opt+"\n", 0, 0)
			if r.Pan != want {
				t.Errorf("pan=%s: %v, want %v", opt, r.Pan, want)
			}
		}
	})
	t.Run("strip", func(t *testing.T) {
		r, _ := region(t, "0 p.pat strip=loop\n", 0, 0)
		if r.Loop != synth.RegionLoopNone || r.VolumeEnvelope.Sustain == 0 {
			t.Errorf("strip=loop: %+v", r)
		}
		r, _ = region(t, "0 p.pat strip=env\n", 0, 0)
		if r.Loop == synth.RegionLoopNone || r.VolumeEnvelope != (synth.DAHDSR{Release: flatRelease}) || r.Attenuation != 0 {
			t.Errorf("strip=env: %+v", r)
		}
		r, _ = region(t, "0 p.pat strip=tail\n", 0, 0)
		if r.End != r.LoopEnd {
			t.Errorf("strip=tail: End %d LoopEnd %d", r.End, r.LoopEnd)
		}
		r, _ = region(t, "0 p.pat strip=loop,env\n", 0, 0)
		if r.Loop != synth.RegionLoopNone || r.VolumeEnvelope.Sustain != 0 {
			t.Errorf("strip=loop,env: %+v", r)
		}
	})
	t.Run("drums lose the loop and the envelope unless kept", func(t *testing.T) {
		r, _ := region(t, "drumset 0\n36 p.pat\n", synth.DrumBank, 0)
		if r.Loop != synth.RegionLoopNone || r.VolumeEnvelope.Sustain != 0 {
			t.Errorf("drum: %+v", r)
		}
		r, _ = region(t, "drumset 0\n36 p.pat keep=loop\n", synth.DrumBank, 0)
		if r.Loop == synth.RegionLoopNone || r.VolumeEnvelope.Sustain != 0 {
			t.Errorf("keep=loop: %+v", r)
		}
		r, _ = region(t, "drumset 0\n36 p.pat keep=env\n", synth.DrumBank, 0)
		if r.Loop != synth.RegionLoopNone || r.VolumeEnvelope.Sustain == 0 {
			t.Errorf("keep=env: %+v", r)
		}
		r, _ = region(t, "drumset 0\n36 p.pat keep=loop,envelope\n", synth.DrumBank, 0)
		if r.Loop == synth.RegionLoopNone || r.VolumeEnvelope.Sustain == 0 {
			t.Errorf("keep=loop,envelope: %+v", r)
		}
	})
	t.Run("unsupported options and directives are counted", func(t *testing.T) {
		_, info := region(t, `soundfont a.sf2
opt -EFreverb=0
soundfont b.sf2
%font x
0 p.pat tune=2 rate=3 fc=100 keep=bogus strip=tail tune=1 flag
1 %font a.sf2 0 0
`, 0, 0)
		wantDir := map[string]int{"soundfont": 2, "opt": 1, "%font": 2}
		wantOpt := map[string]int{"tune": 2, "rate": 1, "fc": 1, "keep=bogus": 1, "flag": 1}
		if fmt.Sprint(info.Directives) != fmt.Sprint(wantDir) {
			t.Errorf("directives %v, want %v", info.Directives, wantDir)
		}
		if fmt.Sprint(info.Options) != fmt.Sprint(wantOpt) {
			t.Errorf("options %v, want %v", info.Options, wantOpt)
		}
	})
	t.Run("bad values are ignored and reported", func(t *testing.T) {
		r, info := region(t, "0 p.pat amp=x note=200 pan=up\ndrumset 0\n36 p.pat note=abc\n", 0, 0)
		if r.Attenuation != 0 || r.Pan != (7-7.5)/7.5 || len(info.Problems) != 4 {
			t.Errorf("region %+v problems %q", r, info.Problems)
		}
	})
}

func TestConfigReplacementsAndRanges(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte(`bank 0
0 a.pat
0 b.pat
128 a.pat
-1 a.pat
bank 200
bank x
1 a.pat
drumset 0
36 a.pat
36 b.pat
drumset 129
37 a.pat
`)},
		"a.pat": patchFile(sineWave(), "A"),
		"b.pat": patchFile(sineWave(), "B"),
	}
	wt, info := loadCfg(t, fsys, ConfigOptions{})
	if p := findPreset(t, wt, 0, 0); p.Name != "B" {
		t.Errorf("a later line must replace the program: %q", p.Name)
	}
	if len(wt.Presets) != 3 {
		t.Errorf("presets %+v", wt.Presets)
	}
	set := findPreset(t, wt, synth.DrumBank, 0)
	// Key 36 was replaced by the later line; the invalid drumset line
	// changed nothing, so key 37 is in the same set.
	if len(set.Regions) != 2 || set.Regions[0].KeyLo != 36 || set.Regions[0].Sample != 1 || set.Regions[1].KeyLo != 37 {
		t.Errorf("a later drum line must replace the key: %+v", set.Regions)
	}
	if len(info.Problems) != 5 {
		t.Errorf("problems %q", info.Problems)
	}
	// The program after the bad banks is in bank 0 still.
	findPreset(t, wt, 0, 1)
}

func TestConfigSourceLimits(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("0 a.pat\nsource timidity.cfg\n")},
		"a.pat":        patchFile(sineWave(), "A"),
	}
	_, info, err := LoadConfigWithOptions(fsys, "timidity.cfg", ConfigOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Files != maxSourceDepth+1 || len(info.Problems) == 0 {
		t.Errorf("a self including file: %+v", info)
	}

	// A file that sources a hundred others.
	var b strings.Builder
	b.WriteString("0 a.pat\n")
	fsys = fstest.MapFS{"timidity.cfg": {Data: nil}, "a.pat": patchFile(sineWave(), "A")}
	fsys["leaf.cfg"] = &fstest.MapFile{Data: []byte("1 a.pat\n")}
	for range 100 {
		b.WriteString("source leaf.cfg\n")
	}
	fsys["timidity.cfg"].Data = []byte(b.String())
	if _, _, err := LoadConfigWithOptions(fsys, "timidity.cfg", ConfigOptions{}); !errors.Is(err, ErrFormat) {
		t.Errorf("100 sources: error %v, want ErrFormat", err)
	}

	big := strings.Repeat("# padding padding padding\n", maxConfigBytes/26+1)
	fsys = fstest.MapFS{"timidity.cfg": {Data: []byte(big)}}
	if _, err := LoadConfig(fsys, "timidity.cfg"); !errors.Is(err, ErrFormat) {
		t.Errorf("large file: error %v, want ErrFormat", err)
	}

	many := strings.Repeat("\n", maxConfigLines+1)
	fsys = fstest.MapFS{"timidity.cfg": {Data: []byte(many)}}
	if _, err := LoadConfig(fsys, "timidity.cfg"); !errors.Is(err, ErrFormat) {
		t.Errorf("many lines: error %v, want ErrFormat", err)
	}
}

func TestConfigBudgets(t *testing.T) {
	w := newWave(constant16(2000, 1000))
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("0 a.pat\n1 b.pat\n2 a.pat\n")},
		"a.pat":        patchFile(w, "A"),
		"b.pat":        patchFile(w, "B"),
	}
	t.Run("bytes", func(t *testing.T) {
		// Each patch holds 4000 bytes: the second does not fit.
		wt, info, err := LoadConfigWithOptions(fsys, "timidity.cfg", ConfigOptions{MaxBytes: 10000})
		if err != nil {
			t.Fatal(err)
		}
		if info.Invalid != 1 || len(wt.Presets) != 2 {
			t.Errorf("presets %d, %+v", len(wt.Presets), info)
		}
	})
	t.Run("regions", func(t *testing.T) {
		_, _, err := LoadConfigWithOptions(fsys, "timidity.cfg", ConfigOptions{MaxRegions: 2})
		if !errors.Is(err, ErrFormat) {
			t.Errorf("error %v, want ErrFormat", err)
		}
	})
}

func TestConfigRegionsFollowPatchKeyRanges(t *testing.T) {
	lo, hi := sineWave(), newWave(sine16(4410, 50))
	lo.high, hi.low, hi.root = keyHzMilli(70), keyHzMilli(70)+1000, 882000
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("0 p.pat\n")},
		"p.pat":        {Data: tPatch{waves: []tWave{lo, hi}}.bytes()},
	}
	wt, _ := loadCfg(t, fsys, ConfigOptions{})
	rs := findPreset(t, wt, 0, 0).Regions
	if len(rs) != 2 || rs[0].KeyLo != 0 || rs[0].KeyHi != 70 || rs[1].KeyLo != 71 || rs[1].KeyHi != 127 {
		t.Errorf("regions %+v", rs)
	}
	checkBank(t, wt)
	// Through the engine: key 57 plays the low wave at 220 Hz.
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(0, 57)})[2000:]); math.Abs(f-220) > 1 {
		t.Errorf("frequency %v", f)
	}
}

func TestConfigDrumWithoutNotePlaysTheRecording(t *testing.T) {
	// Root C4 (261.63 Hz at 26163 Hz), half scaling pivoting at A4: a pivot
	// shift must not move a drum that plays at the recorded pitch.
	w := newWave(sine16(26163, 100))
	w.rate, w.root = 26163, 261630
	w.modes = mode16Bit | modeLoop
	w.loopStart, w.loopEnd = 2*1000, 2*20000
	w.scaleFact, w.scaleFreq = 512, 69
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("drumset 0\n40 d.pat keep=loop\n41 d.pat note=69 keep=loop\n")},
		"d.pat":        patchFile(w, "D"),
	}
	wt, _ := loadCfg(t, fsys, ConfigOptions{})
	// Key 40: the recording, 261.63 Hz.
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(9, 40)})[2000:]); math.Abs(f-261.63) > 1 {
		t.Errorf("drum without note: %v Hz, want the recorded 261.63", f)
	}
	// note=69 is the scale key: nine semitones above the root, 440 Hz.
	if f := frequency(render(t, wt, testRate/2, event{0, noteOn(9, 41)})[2000:]); math.Abs(f-440) > 1.5 {
		t.Errorf("drum with note=69: %v Hz, want 440", f)
	}
}

func TestConfigSourceKeepsItsFileSystem(t *testing.T) {
	root := fstest.MapFS{
		"x/y.cfg":         {Data: []byte("dir pats\n0 near\nsource nested.cfg\n")},
		"x/nested.cfg":    {Data: []byte("1 near\n")},
		"x/near.pat":      {Data: nil},
		"x/pats/near.pat": patchFile(sineWave(), "Near"),
	}
	delete(root, "x/near.pat")
	fsys := fstest.MapFS{"timidity.cfg": {Data: []byte("source /x/y.cfg\n")}}
	wt, info := loadCfg(t, fsys, ConfigOptions{Root: root})
	if info.Files != 3 || len(wt.Presets) != 2 {
		t.Errorf("presets %d, info %+v", len(wt.Presets), info)
	}
}

func TestConfigRelativeDirIsRelativeToItsFile(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg":      {Data: []byte("source sub/inc.cfg\n0 here\n")},
		"sub/inc.cfg":       {Data: []byte("dir pats\n1 deep\n")},
		"sub/pats/deep.pat": patchFile(sineWave(), "Deep"),
		"here.pat":          patchFile(sineWave(), "Here"),
	}
	wt, info := loadCfg(t, fsys, ConfigOptions{})
	if info.Missing != 0 || len(wt.Presets) != 2 {
		t.Errorf("presets %d, info %+v", len(wt.Presets), info)
	}
}

func TestConfigUnreadableSourceIsAProblem(t *testing.T) {
	fsys := fstest.MapFS{
		"timidity.cfg": {Data: []byte("0 a.pat\nsource adir\nsource missing.cfg\n1 a.pat\n")},
		"a.pat":        patchFile(sineWave(), "A"),
		"adir/f":       {Data: []byte("x")},
	}
	wt, info := loadCfg(t, fsys, ConfigOptions{})
	if len(wt.Presets) != 2 || len(info.Problems) != 2 {
		t.Errorf("presets %d, problems %q", len(wt.Presets), info.Problems)
	}
}
