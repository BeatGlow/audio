package mod

import (
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("MOD", headerSize, matchesSignature, Load, NewPaulaReplay[int32], (*Module).Metadata)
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
