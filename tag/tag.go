// Package tag defines the shared vocabulary for normalized audio metadata.
package tag

// Key identifies a normalized metadata field.
type Key string

const (
	// Title identifies the title of the selected recording.
	Title Key = "title"
	// Artist identifies a performer credited on the selected recording.
	Artist Key = "artist"
	// Album identifies the album containing the recording.
	Album Key = "album"
	// AlbumArtist identifies a performer credited for the album.
	AlbumArtist Key = "album_artist"
	// NowPlaying identifies a live title supplied by a stream.
	NowPlaying Key = "now_playing"
	// Station identifies the station or service carrying a stream.
	Station Key = "station"
)
