package tagdata

import "github.com/BeatGlow/audio/tag"

// Metadata converts the parsed tags and artwork to a public snapshot.
func (result Result) Metadata() tag.Metadata {
	var fields []tag.SourceTag
	for _, field := range result.Texts {
		fields = append(fields, tag.SourceTag{
			Namespace:  field.Namespace,
			Name:       field.Name,
			Qualifier:  field.Qualifier,
			Values:     field.Values,
			Language:   field.Language,
			Locale:     field.Locale,
			Scope:      tag.Scope(field.Scope),
			Key:        field.Key,
			Normalized: field.Normalized,
		})
	}
	var artwork []tag.Artwork
	for _, image := range result.Pictures {
		artwork = append(
			artwork,
			tag.NewArtwork(
				image.MIMEType,
				tag.ArtworkRole(image.Role),
				image.Description,
				image.Size,
				image.Open,
			),
		)
	}
	return tag.NewMetadata(fields, artwork)
}
