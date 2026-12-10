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
package mp4
