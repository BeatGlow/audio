package stm

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	audio.Register(tracker.DecoderRegistration("STM", 32, func(p []byte) bool {
		return len(p) >= 32 && isRegisteredSTM(p)
	}, Load, NewReplay[int32], (*Module).Metadata))
}

// Metadata returns the tags parsed from the STM module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "STM",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}

func isRegisteredSTM(header []byte) bool {
	if len(header) < 32 || header[28] != 26 && header[28] != 2 || header[29] != 2 || header[30] != 2 {
		return false
	}
	for _, b := range header[20:28] {
		if b < 32 || b >= 127 {
			return false
		}
	}
	return true
}
