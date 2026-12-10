package gus

import (
	"bytes"
	"context"
	"io/fs"
	"path"

	"github.com/BeatGlow/audio/synth"
)

func init() {
	synth.RegisterBank(patchFormat{})
	synth.RegisterBank(configFormat{})
}

// patchFormat registers single patches with [synth.LoadBank]; the patch is
// program 0 of bank 0.
type patchFormat struct{}

func (patchFormat) Name() string         { return "gus-patch" }
func (patchFormat) Extensions() []string { return []string{".pat"} }

// Probe matches "GF1PATCH".
func (patchFormat) Probe(head []byte) bool { return bytes.HasPrefix(head, []byte("GF1PATCH")) }

func (patchFormat) Load(ctx context.Context, fsys fs.FS, name string) (*synth.Wavetable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	p, err := LoadPatch(f)
	if err != nil {
		return nil, err
	}
	label := p.Name
	if label == "" {
		label = path.Base(name)
	}
	return &synth.Wavetable{
		Name:    label,
		Samples: p.Samples,
		Presets: []synth.Preset{{Name: label, Program: 0, Regions: p.Regions}},
	}, nil
}

// configFormat registers TiMidity configurations with [synth.LoadBank].
// Absolute directories in the file resolve within the same file system.
type configFormat struct{}

func (configFormat) Name() string         { return "timidity" }
func (configFormat) Extensions() []string { return []string{".cfg"} }

// Probe never matches: a configuration is text without a signature.
func (configFormat) Probe([]byte) bool { return false }

func (configFormat) Load(ctx context.Context, fsys fs.FS, name string) (*synth.Wavetable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wt, _, err := LoadConfigWithOptions(fsys, name, ConfigOptions{Root: fsys})
	return wt, err
}
