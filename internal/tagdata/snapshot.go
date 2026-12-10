package tagdata

import "github.com/BeatGlow/audio/tag"

// Metadata converts the parsed tags and artwork to a public snapshot.
func (result Result) Metadata() tag.Metadata {
	return tag.NewMetadata(result.Texts, result.Pictures)
}
