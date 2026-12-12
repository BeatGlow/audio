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
//
// Probing reads the first 1 KiB, enough for the EBML header and the segment
// id. Opening reads the EBML header, the segment header and the Info and
// Tracks elements in full (4 MiB each at most), and skips the other elements
// before the first cluster by seeking. It then reads the first packet of
// each audio track from the first clusters, up to 4096 packets in all. With
// random access it also walks the top-level elements of the whole segment:
// one header per element and the 16 bytes that start each cluster, and the
// Cues (16 MiB at most). Unless [media.MetadataNone] is set it reads the
// Tags in full (16 MiB at most) and the headers of the attachments, not
// their data. The walk makes the cost depend on the number of clusters, so
// on the file size. [media.MetadataTextOnly] drops the picture entries
// without reading less. [media.StreamLengther] reads every packet of the
// file to add up the durations for codecs with an exact packet length, and
// reads nothing for the others. [media.Probe] does not call it, so a probe
// reports only the length the Info element gives. Forward-only input reads from the start up
// to the first cluster, parses the Tags and Cues it passes and does not
// walk.
package matroska
