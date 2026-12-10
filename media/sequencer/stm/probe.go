package stm

import (
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = 32

// probe reports whether header, the start of a file, begins an STM module.
func probe(header []byte) bool {
	return len(header) >= probeSize && isRegisteredSTM(header)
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
