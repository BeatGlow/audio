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
//
// Probing reads nothing, because [Container.MatchInput] claims the input by
// its handle. Opening a drive reads its table of contents with one request
// and no audio sectors. Opening a CUE sheet reads the sheet text (at most 1
// MiB), then opens each BIN file the sheet names and takes its size, without
// reading sectors. The cost does not depend on the disc or image size. The
// metadata is the track count, which [media.MetadataNone] skips, and there
// is no artwork. There is no [media.StreamLengther]: the length comes from
// the table of contents or the BIN size.
package cdda
