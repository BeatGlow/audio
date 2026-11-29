package it

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("IT", 4, func(p []byte) bool {
		return len(p) >= 4 && string(p[:4]) == "IMPM"
	}, Load, NewReplay[int32], (*Module).Metadata)
}

// Metadata returns the tags parsed from the IT module.
func (m *Module) Metadata() audio.Metadata {
	if m.Title == "" {
		return audio.Metadata{}
	}
	return audio.NewMetadata([]audio.SourceTag{{
		Key:       tag.Title,
		Namespace: "IT",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
