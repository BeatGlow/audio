// Package mp4 reads and writes MP4 and M4A files.
//
// The demuxer needs random access input. It offers every audio track as a
// stream and reads progressive and fragmented files. Ticks are those of each
// track's media timescale. An edit list with several windows, a trailing empty
// edit or a rate other than 1.0 is refused.
//
// Seeking is exact: [media.PacketSeeker.SeekPacket] finds the last access unit
// at or before a time, so the decoder's pre-roll decides where decoding starts.
//
// The demuxer identifies AAC, ALAC, Opus, FLAC and DTS from the sample entry. A
// track with another codec, such as AC-3, is listed with an empty codec and its
// sample entry type as [media.Stream.NativeID]. DTS Express (dtse) has no
// decoder, so its track stays unidentified.
//
// The muxer accepts AAC-LC, ALAC and FLAC streams and needs a destination that
// seeks. DTS is read only.
//
// Probing reads the first 16 bytes. Opening needs random access. For each
// audio track it walks the top-level box headers (16 bytes each) and reads
// the ftyp and moov boxes in full (up to 8 MiB), so the moov box is read
// again for every audio track. For a fragmented file it also reads the body
// of every moof box, which grows with the number of fragments. For AAC it
// reads the first 16 access units of each track, and for DTS the first one.
// The moov box holds the sample tables, so the cost depends on the file
// size. Unless [media.MetadataNone] is set it walks the moov box a second
// time for the tags and reads the text items in full and only the head of
// each cover item, so [media.MetadataTextOnly] drops the picture entries
// without reading less. There is no [media.StreamLengther]: the length comes
// from the sample tables. Forward-only input fails with
// [media.ErrSeekRequired].
package mp4
