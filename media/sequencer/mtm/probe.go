package mtm

import (
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = 3

// probe reports whether header, the start of a file, begins an MTM module.
func probe(header []byte) bool {
	return len(header) >= probeSize && string(header[:probeSize]) == "MTM"
}

// Metadata returns the tags parsed from the MTM module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "MTM",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}

// newRegisteredReplay prepares the replay with the default options.
func newRegisteredReplay(m *Module) (*Replay[int32], sequencer.ReplayConfig[int32], error) {
	return NewReplay[int32](m)
}
