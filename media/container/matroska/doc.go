// Package matroska reads and writes Matroska and WebM files.
//
// One demuxing container opens both document types and keeps the EBML DocType as
// the file tag "DocType" in the namespace "matroska:ebml". [Container] writes
// Matroska and [WebM] writes WebM, which accepts only Opus and Vorbis.
//
// The demuxer lists every enabled audio track as a stream. A track that uses
// content compression or encryption is listed without a codec, with only its
// Matroska codec ID as NativeID, and delivers no packets. Ticks are those of
// [media.Stream.TimeBase].
//
// The container alone names the codec of AC-3, E-AC-3 and Dolby TrueHD
// tracks, as "ac3", "eac3" and "truehd", from the first frame of each track.
// [media.Probe] needs only this package to report them. Decoding them also
// needs media/codec/ac3, which covers AC-3 and E-AC-3, and media/codec/truehd.
//
// An input with random access seeks. [media.PacketSeeker.SeekPacket] uses the
// Cues, or an index of the clusters when the file has none. Forward-only input
// reads the same packets and the tags that come before the first cluster.
//
// A muxer writes its header with the first packet or at Finish, so add every
// stream first. A destination that seeks gets the segment size and duration at
// Finish, and other destinations get a segment of unknown size.
package matroska
