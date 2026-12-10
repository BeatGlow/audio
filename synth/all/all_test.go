package all_test

import (
	"errors"
	"os"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio/synth"
	_ "github.com/BeatGlow/audio/synth/all"
	"github.com/BeatGlow/audio/synth/dls"
	"github.com/BeatGlow/audio/synth/gus"
)

func TestAllRegistersEveryFormat(t *testing.T) {
	var names []string
	for _, f := range synth.BankFormats() {
		names = append(names, f.Name())
	}
	for _, want := range []string{"sf2", "dls", "sfz", "gus-patch", "timidity"} {
		if !slices.Contains(names, want) {
			t.Errorf("format %q is not registered; have %v", want, names)
		}
	}
}

func TestLoadBankPicksFormat(t *testing.T) {
	sf2Data, err := os.ReadFile("../../testdata/sf2/tones.sf2")
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"tones.sf2":    {Data: sf2Data},
		"misnamed.bin": {Data: sf2Data},
		"bad.bin":      {Data: append([]byte("RIFF\x04\x00\x00\x00DLS "), 0, 0, 0, 0)},
		"bad.dat":      {Data: []byte("GF1PATCH110 truncated")},
		"empty.cfg":    {Data: []byte("# nothing\n")},
		"none.sfz":     {Data: []byte("<region> sample=missing.wav\n")},
	}
	for _, name := range []string{"tones.sf2", "misnamed.bin"} {
		wt, err := synth.LoadBank(t.Context(), fsys, name)
		if err != nil || len(wt.Presets) == 0 {
			t.Errorf("LoadBank(%q) = %v, %v; want a SoundFont", name, wt, err)
		}
	}
	if _, err := synth.LoadBank(t.Context(), fsys, "bad.bin"); !errors.Is(err, dls.ErrFormat) {
		t.Errorf("DLS signature: %v, want dls.ErrFormat", err)
	}
	if _, err := synth.LoadBank(t.Context(), fsys, "bad.dat"); !errors.Is(err, gus.ErrFormat) {
		t.Errorf("GF1PATCH signature: %v, want gus.ErrFormat", err)
	}
	for _, name := range []string{"empty.cfg", "none.sfz"} {
		_, err := synth.LoadBank(t.Context(), fsys, name)
		if err == nil || errors.Is(err, synth.ErrUnknownBank) {
			t.Errorf("LoadBank(%q): %v, want the loader's own error", name, err)
		}
	}
}
