package s3m

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
)

func init() {
	tracker.RegisterFormat("S3M", 48, func(p []byte) bool {
		return len(p) >= 48 && string(p[44:48]) == "SCRM"
	}, Load, NewReplay[int32], (*Module).Metadata)
}

// Metadata returns the tags parsed from the S3M module.
func (m *Module) Metadata() audio.Metadata {
	if m.Title == "" {
		return audio.Metadata{}
	}
	return audio.NewMetadata([]audio.SourceTag{{
		Key:       tag.Title,
		Namespace: "S3M",
		Name:      "title",
		Values:    []string{m.Title},
	}}, nil)
}
