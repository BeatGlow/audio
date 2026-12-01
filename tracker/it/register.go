package it

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	audio.Register(tracker.DecoderRegistration("IT", 4, func(p []byte) bool {
		return len(p) >= 4 && string(p[:4]) == "IMPM"
	}, Load, NewReplay[int32], (*Module).Metadata))
}

// Metadata returns the tags parsed from the IT module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "IT",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
