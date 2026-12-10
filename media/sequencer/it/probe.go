package it

import (
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = 4

// probe reports whether header, the start of a file, begins an IT module.
func probe(header []byte) bool {
	return len(header) >= probeSize && string(header[:probeSize]) == "IMPM"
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
