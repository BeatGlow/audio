package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

type infoReport struct {
	Codec               string        `json:"codec,omitempty" yaml:"codec,omitempty"`
	SampleRateHz        int           `json:"sample_rate_hz,omitempty" yaml:"sample_rate_hz,omitempty"`
	DecodedSampleRateHz int           `json:"decoded_sample_rate_hz,omitempty" yaml:"decoded_sample_rate_hz,omitempty"`
	Channels            int           `json:"channels,omitempty" yaml:"channels,omitempty"`
	ChannelLayout       audio.Layout  `json:"channel_layout,omitempty" yaml:"channel_layout,omitempty"`
	DurationMS          *int64        `json:"duration_ms,omitempty" yaml:"duration_ms,omitempty"`
	Metadata            []infoTag     `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	Artwork             []infoArtwork `json:"artwork,omitempty" yaml:"artwork,omitempty"`
}

type infoTag struct {
	Key              string   `json:"key,omitempty" yaml:"key,omitempty"`
	Namespace        string   `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	Name             string   `json:"name" yaml:"name"`
	Qualifier        string   `json:"qualifier,omitempty" yaml:"qualifier,omitempty"`
	Values           []string `json:"values" yaml:"values"`
	NormalizedValues []string `json:"normalized_values,omitempty" yaml:"normalized_values,omitempty"`

	label string
}

type infoArtwork struct {
	MIMEType    string `json:"mime_type,omitempty" yaml:"mime_type,omitempty"`
	Role        string `json:"role" yaml:"role"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	SizeBytes   *int64 `json:"size_bytes,omitempty" yaml:"size_bytes,omitempty"`
}

var infoTagLabels = map[tag.Key]struct{ key, label string }{
	tag.Title:        {key: "title", label: "Title"},
	tag.Artists:      {key: "artist", label: "Artist"},
	tag.Album:        {key: "album", label: "Album"},
	tag.AlbumArtists: {key: "album_artist", label: "Album artist"},
	tag.NowPlaying:   {key: "now_playing", label: "Now playing"},
	tag.Station:      {key: "station", label: "Station"},
	tag.Genres:       {key: "genre", label: "Genre"},
	tag.Date:         {key: "date", label: "Date"},
	tag.TrackNumber:  {key: "track_number", label: "Track number"},
	tag.DiscNumber:   {key: "disc_number", label: "Disc number"},
	tag.TrackCount:   {key: "track_count", label: "Track count"},
	tag.DiscCount:    {key: "disc_count", label: "Disc count"},
}

func (r *infoReport) addMetadata(metadata tag.Metadata) {
	for _, field := range metadata.SourceTags() {
		if r.Codec == "" {
			switch field.Namespace {
			case "CDDA", "IT", "MOD", "MTM", "S3M", "STM", "XM":
				r.Codec = field.Namespace
			}
		}
		known := infoTagLabels[field.Key]
		label := known.label
		if label == "" {
			label = field.Name
			if field.Namespace != "" {
				label = field.Namespace + "/" + label
			}
		}
		if field.Qualifier != "" {
			label += " (" + field.Qualifier + ")"
		}
		r.Metadata = append(r.Metadata, infoTag{
			Key:              known.key,
			Namespace:        field.Namespace,
			Name:             field.Name,
			Qualifier:        field.Qualifier,
			Values:           field.Values,
			NormalizedValues: field.Normalized,
			label:            label,
		})
	}
	for _, image := range metadata.Artwork() {
		role := "other"
		switch image.Role {
		case tag.ArtworkFront:
			role = "front_cover"
		case tag.ArtworkBack:
			role = "back_cover"
		}
		item := infoArtwork{MIMEType: image.MIMEType, Role: role, Description: image.Description}
		if image.Size >= 0 {
			item.SizeBytes = &image.Size
		}
		r.Artwork = append(r.Artwork, item)
	}
}

func (r infoReport) write(out io.Writer, asJSON, asYAML bool) error {
	switch {
	case asJSON:
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	case asYAML:
		encoder := yaml.NewEncoder(out)
		encoder.SetIndent(2)
		if err := encoder.Encode(r); err != nil {
			return err
		}
		return encoder.Close()
	default:
		return r.writeText(out)
	}
}

func (r infoReport) writeText(out io.Writer) error {
	type row struct{ label, value string }
	var rows []row
	width := 0
	add := func(label, value string) {
		label = printableInfoText(label) + ":"
		width = max(width, utf8.RuneCountInString(label))
		rows = append(rows, row{label: label, value: value})
	}

	if r.Codec != "" {
		add("Codec", r.Codec)
	}
	if r.SampleRateHz > 0 {
		add("Sample rate", fmt.Sprintf("%d Hz", r.SampleRateHz))
	}
	if r.DecodedSampleRateHz > 0 {
		add("Decoded sample rate", fmt.Sprintf("%d Hz", r.DecodedSampleRateHz))
	}
	if r.Channels > 0 {
		layout := fmt.Sprint(r.ChannelLayout)
		switch {
		case slices.Equal(r.ChannelLayout, audio.MonoLayout):
			layout = "(mono)"
		case slices.Equal(r.ChannelLayout, audio.StereoLayout):
			layout = "(stereo)"
		}
		add("Channels", fmt.Sprintf("%d %s", r.Channels, layout))
	}
	if r.DurationMS != nil {
		add("Duration", (time.Duration(*r.DurationMS) * time.Millisecond).String())
	}

	audioRows := len(rows)
	for _, field := range r.Metadata {
		values := field.Values
		if field.NormalizedValues != nil {
			values = field.NormalizedValues
		}
		for _, value := range values {
			add(field.label, printableInfoText(value))
		}
	}
	for _, item := range r.Artwork {
		label := "Artwork"
		switch item.Role {
		case "front_cover":
			label = "Front cover"
		case "back_cover":
			label = "Back cover"
		}
		var details []string
		if item.MIMEType != "" {
			details = append(details, printableInfoText(item.MIMEType))
		}
		if item.Description != "" {
			details = append(details, printableInfoText(item.Description))
		}
		if item.SizeBytes != nil {
			details = append(details, fmt.Sprintf("(%d bytes)", *item.SizeBytes))
		}
		if len(details) == 0 {
			details = append(details, "Embedded image")
		}
		add(label, strings.Join(details, " "))
	}

	var text strings.Builder
	for i, row := range rows {
		if i == audioRows && i > 0 {
			text.WriteByte('\n')
		}
		_, _ = fmt.Fprintf(&text, "%-*s  %s\n", width, row.label, row.value)
	}
	_, err := io.WriteString(out, text.String())
	return err
}

func printableInfoText(value string) string {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsFunc(value, func(r rune) bool {
		return !unicode.IsPrint(r)
	}) {
		return strconv.Quote(value)
	}
	return value
}
