package mod

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("MOD", 1084, func(p []byte) bool {
		return len(p) >= 1084 && string(p[1080:]) == "M.K."
	}, Load, NewReplay[int32], (*Module).Metadata)
}

// Metadata returns the tags parsed from the MOD module.
func (m *Module) Metadata() audio.Metadata {
	if m.Title == "" {
		return audio.Metadata{}
	}
	return audio.NewMetadata([]audio.SourceTag{{
		Key:       tag.Title,
		Namespace: "MOD",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
