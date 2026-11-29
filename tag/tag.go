// Package tag describes audio metadata, including normalized fields, native
// tags, embedded artwork, and snapshots delivered during playback.
package tag

// Key identifies a normalized metadata field.
type Key int

const (
	// Unknown marks a native field without a canonical mapping.
	Unknown Key = iota
	// Title identifies the title of the selected recording.
	Title
	// Artists identifies the performers credited on the selected recording.
	Artists
	// Album identifies the album containing the recording.
	Album
	// AlbumArtists identifies the performers credited for the album.
	AlbumArtists
	// NowPlaying identifies a live title supplied by a stream.
	NowPlaying
	// Station identifies the station or service carrying a stream.
	Station
	// Genres identifies musical styles listed for the recording.
	Genres
	// Date identifies the release or recording date as supplied by the source.
	Date
	// TrackNumber identifies the positive decimal position within a disc or release.
	TrackNumber
	// DiscNumber identifies the positive decimal position within a multi-disc release.
	DiscNumber
)
