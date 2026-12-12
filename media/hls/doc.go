// Package hls reads the segments of an HTTP Live Streaming presentation as
// RFC 8216 describes it.
//
// The package does no networking. The caller supplies a [Fetch] function that
// returns the body of a playlist or segment, so the caller owns connections,
// headers, retries and reconnects. The package parses playlists, picks one
// variant of a multivariant playlist, follows a live playlist with the timing
// of section 6.3.4 and hands out the media segments in order.
//
// A [Reader] yields [Segment] values, or concatenates the segment bodies as
// one stream for [media.NewReader]. The segments may hold MPEG transport
// stream data, or packed audio such as raw ADTS AAC or MP3 with ID3 tags
// (section 3.4). The package does not look into them. The media container
// probes do, so import the formats you expect, for example
// media/container/all.
//
// Supported playlist tags are EXTM3U, EXT-X-VERSION, EXT-X-TARGETDURATION,
// EXT-X-MEDIA-SEQUENCE, EXT-X-DISCONTINUITY-SEQUENCE, EXTINF,
// EXT-X-DISCONTINUITY, EXT-X-ENDLIST, EXT-X-PLAYLIST-TYPE,
// EXT-X-STREAM-INF, EXT-X-MEDIA with TYPE=AUDIO, EXT-X-KEY and
// EXT-X-BYTERANGE. Other tags are ignored.
//
// Not supported, and reported as [media.ErrUnsupported]: encrypted segments
// (EXT-X-KEY with a METHOD other than NONE) and segments in fragmented MP4
// (EXT-X-MAP). The mp4 container needs random access input and cannot read a
// forward-only stream, so the package does not forward fragmented MP4. There
// is no adaptive bitrate switching: one variant is chosen when the reader
// opens.
//
// A packed audio segment starts with an ID3 tag that carries the timestamp.
// [Stream] passes that tag on at the start of the first segment and of each
// run after a discontinuity, and drops it from the other segments, so the
// audio reads as one stream.
//
// A live playlist, one without EXT-X-ENDLIST, is reloaded. Playback starts
// no closer than three target durations to the end of the playlist (section
// 6.3.3). The target duration paces the reloads, and half of it applies after
// a reload that found no change (section 6.3.4). Segments are tracked by media
// sequence number. If the playlist slides past segments that were not read,
// the reader skips to the oldest available one and marks it as a
// discontinuity.
package hls
