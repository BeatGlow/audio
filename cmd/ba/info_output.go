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
	Container string        `json:"container,omitempty" yaml:"container,omitempty"`
	Sequencer string        `json:"sequencer,omitempty" yaml:"sequencer,omitempty"`
	Bank      string        `json:"bank,omitempty" yaml:"bank,omitempty"`
	Streams   []infoStream  `json:"streams,omitempty" yaml:"streams,omitempty"`
	Metadata  []infoTag     `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	Artwork   []infoArtwork `json:"artwork,omitempty" yaml:"artwork,omitempty"`
}

// infoStream describes one stream as the container names it.
type infoStream struct {
	Index               int          `json:"index" yaml:"index"`
	Codec               string       `json:"codec,omitempty" yaml:"codec,omitempty"`
	NativeID            string       `json:"native_id,omitempty" yaml:"native_id,omitempty"`
	SampleRateHz        int          `json:"sample_rate_hz,omitempty" yaml:"sample_rate_hz,omitempty"`
	DSDRateHz           int          `json:"dsd_rate_hz,omitempty" yaml:"dsd_rate_hz,omitempty"`
	DecodedSampleRateHz int          `json:"decoded_sample_rate_hz,omitempty" yaml:"decoded_sample_rate_hz,omitempty"`
	Channels            int          `json:"channels,omitempty" yaml:"channels,omitempty"`
	ChannelLayout       audio.Layout `json:"channel_layout,omitempty" yaml:"channel_layout,omitempty"`
	DurationMS          *int64       `json:"duration_ms,omitempty" yaml:"duration_ms,omitempty"`
	DurationEstimated   bool         `json:"duration_estimated,omitempty" yaml:"duration_estimated,omitempty"`
	UnityNote           *int         `json:"unity_note,omitempty" yaml:"unity_note,omitempty"`
	Loops               []infoLoop   `json:"loops,omitempty" yaml:"loops,omitempty"`
}

// infoLoop is a sample loop in frames. The end is exclusive.
type infoLoop struct {
	StartFrame int64  `json:"start_frame" yaml:"start_frame"`
	EndFrame   int64  `json:"end_frame" yaml:"end_frame"`
	Mode       string `json:"mode" yaml:"mode"`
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

	tag.ReplayGainTrackGain: {key: "replaygain_track_gain", label: "ReplayGain track gain"},
	tag.ReplayGainTrackPeak: {key: "replaygain_track_peak", label: "ReplayGain track peak"},
	tag.ReplayGainAlbumGain: {key: "replaygain_album_gain", label: "ReplayGain album gain"},
	tag.ReplayGainAlbumPeak: {key: "replaygain_album_peak", label: "ReplayGain album peak"},
	tag.R128TrackGain:       {key: "r128_track_gain", label: "R128 track gain"},
	tag.R128AlbumGain:       {key: "r128_album_gain", label: "R128 album gain"},

	tag.Composers:                 {key: "composer", label: "Composer"},
	tag.Performers:                {key: "performer", label: "Performer"},
	tag.Conductors:                {key: "conductor", label: "Conductor"},
	tag.SortTitle:                 {key: "sort_title", label: "Sort title"},
	tag.SortArtist:                {key: "sort_artist", label: "Sort artist"},
	tag.SortAlbumArtist:           {key: "sort_album_artist", label: "Sort album artist"},
	tag.Compilation:               {key: "compilation", label: "Compilation"},
	tag.OriginalDate:              {key: "original_date", label: "Original date"},
	tag.DiscSubtitle:              {key: "disc_subtitle", label: "Disc subtitle"},
	tag.Labels:                    {key: "label", label: "Label"},
	tag.CatalogNumbers:            {key: "catalog_number", label: "Catalog number"},
	tag.Comment:                   {key: "comment", label: "Comment"},
	tag.MusicBrainzTrackID:        {key: "musicbrainz_track_id", label: "MusicBrainz track ID"},
	tag.MusicBrainzRecordingID:    {key: "musicbrainz_recording_id", label: "MusicBrainz recording ID"},
	tag.MusicBrainzReleaseID:      {key: "musicbrainz_release_id", label: "MusicBrainz release ID"},
	tag.MusicBrainzReleaseGroupID: {key: "musicbrainz_release_group_id", label: "MusicBrainz release group ID"},
	tag.MusicBrainzArtistIDs:      {key: "musicbrainz_artist_id", label: "MusicBrainz artist ID"},
	tag.MusicBrainzAlbumArtistIDs: {key: "musicbrainz_album_artist_id", label: "MusicBrainz album artist ID"},
	tag.BPM:                       {key: "bpm", label: "BPM"},
	tag.InitialKey:                {key: "initial_key", label: "Initial key"},
}

func (r *infoReport) addMetadata(metadata tag.Metadata) {
	for _, field := range metadata.SourceTags() {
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

	if r.Container != "" {
		add("Container", printableInfoText(r.Container))
	}
	if r.Sequencer != "" {
		add("Sequencer", printableInfoText(r.Sequencer))
	}
	if r.Bank != "" {
		add("Bank", printableInfoText(r.Bank))
	}
	for _, stream := range r.Streams {
		add(fmt.Sprintf("Stream %d", stream.Index), stream.text())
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

// text is the one-line description of a stream.
func (s infoStream) text() string {
	var parts []string
	switch {
	case s.Codec == "" && s.NativeID == "":
		// A sequencer source is rendered and has no codec.
	case s.Codec == "":
		parts = append(parts, "unknown codec ["+printableInfoText(s.NativeID)+"]")
	case s.NativeID != "" && s.NativeID != s.Codec:
		parts = append(parts, s.Codec+" ["+printableInfoText(s.NativeID)+"]")
	default:
		parts = append(parts, s.Codec)
	}
	switch {
	case s.DSDRateHz > 0:
		parts = append(parts, fmt.Sprintf("%d Hz one-bit", s.DSDRateHz))
	case s.SampleRateHz > 0:
		parts = append(parts, fmt.Sprintf("%d Hz", s.SampleRateHz))
	}
	if s.DecodedSampleRateHz > 0 {
		parts = append(parts, fmt.Sprintf("decoded at %d Hz", s.DecodedSampleRateHz))
	}
	if s.Channels > 0 {
		layout := fmt.Sprint(s.ChannelLayout)
		switch {
		case slices.Equal(s.ChannelLayout, audio.MonoLayout):
			layout = "mono"
		case slices.Equal(s.ChannelLayout, audio.StereoLayout):
			layout = "stereo"
		}
		noun := "channels"
		if s.Channels == 1 {
			noun = "channel"
		}
		parts = append(parts, fmt.Sprintf("%d %s (%s)", s.Channels, noun, layout))
	}
	if s.DurationMS != nil {
		duration := (time.Duration(*s.DurationMS) * time.Millisecond).String()
		if s.DurationEstimated {
			duration = "about " + duration
		}
		parts = append(parts, duration)
	}
	if s.UnityNote != nil {
		parts = append(parts, fmt.Sprintf("unity note %d", *s.UnityNote))
	}
	for _, loop := range s.Loops {
		parts = append(parts, fmt.Sprintf("%s loop of frames %d to %d", loop.Mode, loop.StartFrame, loop.EndFrame-1))
	}
	return strings.Join(parts, ", ")
}
