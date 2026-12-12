package tagdata

import (
	"strings"

	"github.com/BeatGlow/audio/tag"
)

// CommonKey maps a Vorbis comment or APEv2 item name, in any case, to its key.
// The names follow the MusicBrainz Picard tag mapping table (Vorbis and APEv2
// columns), https://picard-docs.musicbrainz.org/en/latest/_static/MusicBrainz_Picard_Tag_Map.html,
// with a few extra read-only aliases from the Vorbis comment field names
// recommendation (DESCRIPTION, ORGANIZATION) and common taggers (INITIALKEY).
// Note that MUSICBRAINZ_TRACKID names the recording and
// MUSICBRAINZ_RELEASETRACKID the release track, as in the Picard table. It
// returns tag.Unknown for other names.
func CommonKey(name string) tag.Key {
	switch strings.ToUpper(name) {
	case "COMPOSER":
		return tag.Composers
	case "PERFORMER":
		return tag.Performers // "Name (role)".
	case "CONDUCTOR":
		return tag.Conductors
	case "TITLESORT":
		return tag.SortTitle
	case "ARTISTSORT":
		return tag.SortArtist
	case "ALBUMARTISTSORT":
		return tag.SortAlbumArtist
	case "COMPILATION":
		return tag.Compilation
	case "ORIGINALDATE":
		return tag.OriginalDate
	case "DISCSUBTITLE":
		return tag.DiscSubtitle
	case "LABEL", "ORGANIZATION":
		return tag.Labels
	case "CATALOGNUMBER":
		return tag.CatalogNumbers
	case "COMMENT", "DESCRIPTION":
		return tag.Comment
	case "MUSICBRAINZ_RELEASETRACKID":
		return tag.MusicBrainzTrackID
	case "MUSICBRAINZ_TRACKID":
		return tag.MusicBrainzRecordingID
	case "MUSICBRAINZ_ALBUMID":
		return tag.MusicBrainzReleaseID
	case "MUSICBRAINZ_RELEASEGROUPID":
		return tag.MusicBrainzReleaseGroupID
	case "MUSICBRAINZ_ARTISTID":
		return tag.MusicBrainzArtistIDs
	case "MUSICBRAINZ_ALBUMARTISTID":
		return tag.MusicBrainzAlbumArtistIDs
	case "BPM":
		return tag.BPM
	case "KEY", "INITIALKEY":
		return tag.InitialKey
	}
	return tag.Unknown
}
