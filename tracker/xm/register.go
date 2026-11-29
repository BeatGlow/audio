package xm

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("XM", 17, func(p []byte) bool {
		return len(p) >= 17 && string(p[:17]) == "Extended Module: "
	}, Load, NewReplay[int32], (*Module).Metadata)
}

// Metadata returns the tags parsed from the XM module.
func (m *Module) Metadata() audio.Metadata {
	if m.Title == "" {
		return audio.Metadata{}
	}
	return audio.NewMetadata([]audio.SourceTag{{
		Key:       tag.Title,
		Namespace: "XM",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
