package mtm

import (
	"errors"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("MTM", 3, func(p []byte) bool {
		return len(p) >= 3 && string(p[:3]) == "MTM"
	}, Load, registeredReplay, (*Module).Metadata)
}

// Metadata returns the tags parsed from the MTM module.
func (m *Module) Metadata() audio.Metadata {
	if m.Title == "" {
		return audio.Metadata{}
	}
	return audio.NewMetadata([]audio.SourceTag{{
		Key:       tag.Title,
		Namespace: "MTM",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}

func registeredReplay(m *Module) (*Replay[int32], tracker.ReplayConfig[int32], error) {
	replay, config, err := NewReplay[int32](m, RenaissanceGUS)
	if errors.Is(err, ErrRenaissanceRows) {
		return NewReplay[int32](m, OpenMPT)
	}
	return replay, config, err
}
