package tagdata

import (
	"strings"

	"github.com/BeatGlow/audio/tag"
)

// id3MusicBrainzOwner is the UFID owner identifier of the MusicBrainz
// recording ID, from the Picard tag mapping table (MusicBrainz Recording ID).
const id3MusicBrainzOwner = "http://musicbrainz.org"

// Language written in COMM frames. ID3v2.4 section 4.10 asks for an
// ISO 639-2 code, and "und" is the code for undetermined.
const id3UnknownLanguage = "und"

// TXXX descriptions of the Picard tag mapping table, ID3v2.3 and ID3v2.4
// columns.
const (
	id3CatalogNumberText  = "CATALOGNUMBER"
	id3MBTrackText        = "MusicBrainz Release Track Id"
	id3MBReleaseText      = "MusicBrainz Album Id"
	id3MBReleaseGroupText = "MusicBrainz Release Group Id"
	id3MBArtistText       = "MusicBrainz Artist Id"
	id3MBAlbumArtistText  = "MusicBrainz Album Artist Id"
)

// id3UserTexts lists the keys written as TXXX frames, in write order.
var id3UserTexts = [...]struct {
	key         tag.Key
	description string
}{
	{tag.CatalogNumbers, id3CatalogNumberText},
	{tag.MusicBrainzTrackID, id3MBTrackText},
	{tag.MusicBrainzReleaseID, id3MBReleaseText},
	{tag.MusicBrainzReleaseGroupID, id3MBReleaseGroupText},
	{tag.MusicBrainzArtistIDs, id3MBArtistText},
	{tag.MusicBrainzAlbumArtistIDs, id3MBAlbumArtistText},
}

// id3UserTextKey maps a TXXX description, in any case, to its key.
func id3UserTextKey(description string) tag.Key {
	for _, mapping := range id3UserTexts {
		if strings.EqualFold(description, mapping.description) {
			return mapping.key
		}
	}
	return tag.Unknown
}

// id3NonTextFrame reports whether name is a frame that the text reader takes
// although its identifier does not start with T.
func id3NonTextFrame(name id3FrameID) bool {
	switch name {
	case id3InvolvedList, id3V22Involved, id3Comment, id3V22Comment, id3UniqueFileID, id3V22UniqueFile:
		return true
	}
	return false
}

// appendID3UniqueFileID reads a UFID frame (ID3v2.4 section 4.1): a Latin-1
// owner identifier, a NUL and up to 64 bytes of identifier. Only the
// MusicBrainz owner has a key.
func appendID3UniqueFileID(result *Result, name id3FrameID, data []byte) {
	owner, identifier, found := strings.Cut(string(data), "\x00")
	if !found || identifier == "" {
		return
	}
	field := tag.SourceTag{
		Namespace: id3Namespace,
		Name:      string(name),
		Qualifier: id3Text([]byte(owner), 0),
		Values:    []string{id3Text([]byte(identifier), 0)},
	}
	if strings.EqualFold(owner, id3MusicBrainzOwner) {
		field.Key = tag.MusicBrainzRecordingID
	}
	result.Texts = append(result.Texts, field)
}

// appendID3Comment reads a COMM frame (ID3v2.4 section 4.10): a text
// encoding, a three letter language, a short description and the text. Only
// a frame with an empty description has a key, so Metadata.Comment is the
// first such frame in any language.
func appendID3Comment(result *Result, name id3FrameID, encoding byte, body []byte) {
	if len(body) < 3 {
		return
	}
	language := id3Text(body[:3], 0)
	description, text, _ := cutID3Text(body[3:], encoding)
	value, _, _ := cutID3Text(text, encoding)
	field := tag.SourceTag{
		Namespace: id3Namespace,
		Name:      string(name),
		Qualifier: id3Text(description, encoding),
		Values:    []string{id3Text(value, encoding)},
		Language:  language,
	}
	if field.Qualifier == "" {
		field.Key = tag.Comment
	}
	result.Texts = append(result.Texts, field)
}

// id3Performers renders the role and name pairs of a TMCL frame (ID3v2.4
// section 4.2.2) or IPLS frame (ID3v2.3 section 4.4) as "Name (role)", the
// Picard form for a Vorbis PERFORMER field. A pair with an empty role renders
// as the name. A trailing value without a partner is dropped.
func id3Performers(values []string) []string {
	out := []string{}
	for i := 0; i+1 < len(values); i += 2 {
		role, name := values[i], values[i+1]
		if name == "" {
			continue
		}
		if role != "" {
			name += " (" + role + ")"
		}
		out = append(out, name)
	}
	return out
}

// id3PerformerPair splits "Name (role)" into the role and name of a TMCL
// pair. A value that does not end in a nonempty parenthesized role after a
// nonempty name has no role.
func id3PerformerPair(value string) (role, name string) {
	if strings.HasSuffix(value, ")") {
		if i := strings.LastIndex(value, " ("); i > 0 && i+2 < len(value)-1 {
			return value[i+2 : len(value)-1], value[:i]
		}
	}
	return "", value
}
