package xm

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	audio.Register(tracker.DecoderRegistration("XM", 17, func(p []byte) bool {
		return len(p) >= 17 && string(p[:17]) == "Extended Module: "
	}, Load, NewReplay[int32], (*Module).Metadata))
}

// Metadata returns the tags parsed from the XM module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "XM",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
