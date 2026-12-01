package s3m

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	audio.Register(tracker.DecoderRegistration("S3M", 48, func(p []byte) bool {
		return len(p) >= 48 && string(p[44:48]) == "SCRM"
	}, Load, NewReplay[int32], (*Module).Metadata))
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
