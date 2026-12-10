package sfz

import (
	"testing"
	"testing/fstest"
)

// FuzzParse feeds arbitrary text as an SFZ file and as an included file. It
// must not panic or hang; the result is an error or a valid wavetable.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"<region> sample=a.wav",
		"<control> default_path=x/ #define $K 60\n<group> key=$K\n<region> sample=a.wav loop_mode=loop_sustain",
		"#include \"inc.sfz\"\n<region> sample=b.wav ampeg_sustain=50 pitcheg_depth=100 cutoff=100",
		"/* x */ <global> volume=-3 // y\n<master><group> group=1 off_by=2 <region> sample=a.wav",
		"<region> sample=My File.wav lokey=c#3 hikey=db4",
		"#define $A $A$A\n<region> sample=$A$A",
		"<region sample=a.wav", "<>", "=", "<region>=<region>=", "#include", "#define", "#define $",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		fsys := fstest.MapFS{
			"main.sfz": {Data: []byte(text)},
			"inc.sfz":  {Data: []byte(text)},
			"a.wav":    {Data: rampWav(40)},
			"b.wav":    {Data: rampWav(20)},
		}
		wt, info, err := LoadWithOptions(fsys, "main.sfz", LoadOptions{MaxRegions: 256, MaxSampleFrames: 1000})
		if err != nil {
			return
		}
		if len(wt.Presets) != 1 || len(wt.Presets[0].Regions) != info.Regions || info.Regions == 0 {
			t.Fatalf("presets %d, regions %d, info %+v", len(wt.Presets), len(wt.Presets[0].Regions), info)
		}
		for _, r := range wt.Presets[0].Regions {
			if r.Sample < 0 || r.Sample >= len(wt.Samples) {
				t.Fatalf("sample index %d", r.Sample)
			}
			n := len(wt.Samples[r.Sample].Data)
			if r.KeyLo > r.KeyHi || r.VelLo > r.VelHi || r.Start < 0 || r.End <= r.Start || r.End > n {
				t.Fatalf("bad region %+v", r)
			}
			if r.Loop != 0 && (r.LoopStart < 0 || r.LoopEnd > n || r.LoopEnd-r.LoopStart < 2) {
				t.Fatalf("bad loop %+v", r)
			}
			if r.Attenuation < 0 || r.Pan < -1 || r.Pan > 1 {
				t.Fatalf("bad levels %+v", r)
			}
		}
	})
}
