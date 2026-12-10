package sf2

import (
	"bytes"
	"context"
	"io/fs"

	"github.com/BeatGlow/audio/synth"
)

func init() { synth.RegisterBank(bankFormat{}) }

// bankFormat registers SoundFont 2 and 3 files with [synth.LoadBank].
type bankFormat struct{}

func (bankFormat) Name() string         { return "sf2" }
func (bankFormat) Extensions() []string { return []string{".sf2", ".sf3"} }

// Probe matches "RIFF", a size and "sfbk".
func (bankFormat) Probe(head []byte) bool {
	return len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("sfbk"))
}

func (bankFormat) Load(ctx context.Context, fsys fs.FS, name string) (*synth.Wavetable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Load(f)
}
