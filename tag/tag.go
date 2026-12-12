// Package tag defines audio metadata.
//
// A [Metadata] holds normalized fields, native [SourceTag] values and [Artwork].
// An [Update] delivers a snapshot during playback.
package tag

// Key identifies a normalized metadata field.
type Key int

const (
	Unknown                   Key = iota // Native field without a canonical mapping.
	Title                                // Selected recording title.
	Artists                              // Performers credited on the recording.
	Album                                // Album containing the recording.
	AlbumArtists                         // Performers credited for the album.
	NowPlaying                           // Current title supplied by a live stream.
	Station                              // Station or service carrying the stream.
	Genres                               // Musical styles listed for the recording.
	Date                                 // Release or recording date supplied by the source.
	TrackNumber                          // Positive decimal position within a disc or release.
	DiscNumber                           // Positive decimal position within a multi-disc release.
	TrackCount                           // Number of audio tracks reported by the source.
	DiscCount                            // Number of discs in the release.
	ReplayGainTrackGain                  // ReplayGain 2.0 track gain text, such as "-6.48 dB".
	ReplayGainTrackPeak                  // ReplayGain 2.0 track peak text, such as "0.988525".
	ReplayGainAlbumGain                  // ReplayGain 2.0 album gain text.
	ReplayGainAlbumPeak                  // ReplayGain 2.0 album peak text.
	R128TrackGain                        // Opus R128 track gain text, Q7.8 relative to -23 LUFS.
	R128AlbumGain                        // Opus R128 album gain text, Q7.8 relative to -23 LUFS.
	Composers                            // Composers of the work.
	Performers                           // Performers with their instrument or role, such as "Jane Doe (piano)".
	Conductors                           // Conductors of the performance.
	SortTitle                            // Title as it sorts, such as "Wall, The".
	SortArtist                           // Artist as it sorts.
	SortAlbumArtist                      // Album artist as it sorts.
	Compilation                          // "1" when the release is a compilation of various artists.
	OriginalDate                         // Date of the original release of a reissue.
	DiscSubtitle                         // Title of the disc within a multi-disc release.
	Labels                               // Record labels of the release.
	CatalogNumbers                       // Catalog numbers the labels gave the release.
	Comment                              // Free-text comment.
	MusicBrainzTrackID                   // MusicBrainz release track ID.
	MusicBrainzRecordingID               // MusicBrainz recording ID.
	MusicBrainzReleaseID                 // MusicBrainz release (album) ID.
	MusicBrainzReleaseGroupID            // MusicBrainz release group ID.
	MusicBrainzArtistIDs                 // MusicBrainz IDs of the recording's artists.
	MusicBrainzAlbumArtistIDs            // MusicBrainz IDs of the release's artists.
	BPM                                  // Tempo in beats per minute, as decimal text.
	InitialKey                           // Musical key at the start, such as "Am" or "F#".
)
