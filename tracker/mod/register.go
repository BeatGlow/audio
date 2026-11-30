package mod

import (
	"io"

	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

func init() {
	tracker.RegisterFormat("MOD", headerSize, matchesSignature, loadRegisteredMOD, replayRegisteredMOD, (*registeredMOD).Metadata)
}

type registeredMOD struct {
	*Module
	options ReplayOptions
}

func loadRegisteredMOD(input io.Reader) (*registeredMOD, error) {
	data, err := module.Read(input)
	if err != nil {
		return nil, err
	}
	parsed, err := Parse(data)
	if err != nil {
		return nil, err
	}
	loaded := &registeredMOD{Module: parsed}
	if string(data[headerSize-4:headerSize]) == "N.T." {
		loaded.options.Dialect = NoiseTracker
	}
	return loaded, nil
}

func replayRegisteredMOD(m *registeredMOD) (*Replay[int32], tracker.ReplayConfig[int32], error) {
	return NewPaulaReplayWithOptions[int32](m.Module, m.options)
}

// Metadata returns the tags parsed from the MOD module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "MOD",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
