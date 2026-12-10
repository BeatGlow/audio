package sfz

import (
	"context"
	"io/fs"

	"github.com/BeatGlow/audio/synth"
)

func init() { synth.RegisterBank(bankFormat{}) }

// bankFormat registers SFZ instruments with [synth.LoadBank]. The samples
// are read from fsys, relative to the file.
type bankFormat struct{}

func (bankFormat) Name() string         { return "sfz" }
func (bankFormat) Extensions() []string { return []string{".sfz"} }

// Probe never matches: SFZ is text without a signature.
func (bankFormat) Probe([]byte) bool { return false }

func (bankFormat) Load(ctx context.Context, fsys fs.FS, name string) (*synth.Wavetable, error) {
	wt, _, err := LoadWithOptions(fsys, name, LoadOptions{Context: ctx})
	return wt, err
}
