package s3m

import (
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = 48

// probe reports whether header, the start of a file, begins an S3M module.
func probe(header []byte) bool {
	return len(header) >= probeSize && string(header[44:48]) == "SCRM"
}

// Metadata returns the tags parsed from the S3M module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "S3M",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
