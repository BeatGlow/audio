package xm

import (
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = 17

// probe reports whether header, the start of a file, begins an XM module.
func probe(header []byte) bool {
	return len(header) >= probeSize && string(header[:probeSize]) == "Extended Module: "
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
