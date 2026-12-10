// Package cdda reads audio CDs from optical drives and BIN/CUE images.
//
// An input is a [Drive] or a CUE sheet whose BIN files hold raw 2352-byte audio
// sectors. The input has no byte layout of its own, so the demuxer works from
// the input handle: a drive through its table of contents, a CUE sheet through
// the BIN files it names, which it opens next to the sheet or through
// [media.DemuxOptions.OpenFile].
//
// The demuxer has one stream of 16-bit stereo PCM at 44100 Hz, in ticks of one
// frame. The stream covers the audio tracks of the disc in order, with the audio
// before the first track as a leading part. Data tracks are left out. A packet
// holds up to eight sectors of one track, and seeking lands on a sector. The
// metadata holds the track count and, when a track is selected, its number.
// Track 0 selects the audio before the first track.
package cdda
