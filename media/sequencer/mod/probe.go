package mod

import (
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/tag"
)

// probeSize is the number of leading bytes probe inspects.
const probeSize = headerSize

// probe reports whether header, the start of a file, carries a MOD signature.
// The signature sits at the end of a 1084-byte header, so this is the
// weakest of the module probes.
func probe(data []byte) bool {
	return len(data) >= headerSize &&
		(matchesSignature(data) || pcChannelCount(data[headerSize-4:headerSize]) != 0)
}

// newRegisteredReplay prepares the replay with the default options.
func newRegisteredReplay(m *Module) (*Replay[int32], sequencer.ReplayConfig[int32], error) {
	return NewReplay[int32](m)
}

// Metadata returns the tags parsed from the MOD module.
func (m *Module) Metadata() tag.Metadata {
	if m.Title == "" {
		return tag.Metadata{}
	}
	return tag.NewMetadata([]tag.SourceTag{{
		Key:       tag.Title,
		Namespace: "MOD",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
