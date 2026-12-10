package synth_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio/synth"
)

type fakeBank struct {
	name  string
	exts  []string
	magic string
}

func (f fakeBank) Name() string         { return f.name }
func (f fakeBank) Extensions() []string { return f.exts }
func (f fakeBank) Probe(head []byte) bool {
	return f.magic != "" && bytes.HasPrefix(head, []byte(f.magic))
}
func (f fakeBank) Load(_ context.Context, _ fs.FS, name string) (*synth.Wavetable, error) {
	return &synth.Wavetable{Name: f.name + ":" + name}, nil
}

func TestBankRegistry(t *testing.T) {
	// The registry is process wide; this test is the only one in the
	// package that registers banks.
	base := len(synth.BankFormats())
	byMagic := fakeBank{name: "test-magic", exts: []string{".mgc"}, magic: "MAGIC"}
	byExt := fakeBank{name: "test-ext", exts: []string{".mgc", ".txt1"}}
	synth.RegisterBank(byMagic)
	synth.RegisterBank(byExt)

	got := synth.BankFormats()
	if len(got) != base+2 || got[base].Name() != "test-magic" || got[base+1].Name() != "test-ext" {
		t.Fatalf("formats not in registration order: %d entries", len(got))
	}

	t.Run("duplicate panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("duplicate name did not panic")
			}
		}()
		synth.RegisterBank(fakeBank{name: "test-ext"})
	})

	fsys := fstest.MapFS{
		"a.txt1":     {Data: []byte("plain")},
		"sig.TXT1":   {Data: []byte("MAGIC data")},
		"sig.bin":    {Data: []byte("MAGIC data")},
		"upper.MGC":  {Data: []byte("no signature")},
		"x.unknown":  {Data: []byte("whatever")},
		"empty.txt1": {},
	}
	for _, tc := range []struct{ file, want string }{
		{"a.txt1", "test-ext:a.txt1"},
		{"sig.TXT1", "test-magic:sig.TXT1"},
		{"sig.bin", "test-magic:sig.bin"},
		{"upper.MGC", "test-magic:upper.MGC"},
		{"empty.txt1", "test-ext:empty.txt1"},
	} {
		wt, err := synth.LoadBank(t.Context(), fsys, tc.file)
		if err != nil || wt.Name != tc.want {
			t.Errorf("LoadBank(%q) = %v, %v; want %q", tc.file, wt, err, tc.want)
		}
	}

	_, err := synth.LoadBank(t.Context(), fsys, "x.unknown")
	if !errors.Is(err, synth.ErrUnknownBank) || !strings.Contains(err.Error(), "x.unknown") {
		t.Errorf("unknown file: %v", err)
	}
	_, err = synth.LoadBank(t.Context(), fsys, "missing.sf2")
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "open bank") {
		t.Errorf("missing file: %v", err)
	}
}
