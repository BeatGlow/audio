package codec

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func metadataSnapshot(result tagdata.Result) audio.Metadata {
	var fields []audio.SourceTag
	for _, field := range result.Texts {
		fields = append(fields, audio.SourceTag{
			Namespace:  field.Namespace,
			Name:       field.Name,
			Qualifier:  field.Qualifier,
			Values:     field.Values,
			Language:   field.Language,
			Locale:     field.Locale,
			Scope:      audio.TagScope(field.Scope),
			Key:        field.Key,
			Normalized: field.Normalized,
		})
	}
	var artwork []audio.Artwork
	for _, image := range result.Pictures {
		artwork = append(
			artwork,
			audio.NewArtwork(
				image.MIMEType,
				audio.ArtworkRole(image.Role),
				image.Description,
				image.Size,
				image.Open,
			),
		)
	}
	return audio.NewMetadata(fields, artwork)
}
