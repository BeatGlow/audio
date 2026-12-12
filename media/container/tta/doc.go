// Package tta reads and writes True Audio (.tta) files.
//
// The format is described at
// https://tta.sourceforge.net/en/tta-format-description/. Ticks are sample
// frames and [media.Stream.Frames] is the length the header gives. The seek
// table gives exact seeks: [media.PacketSeeker.SeekPacket] lands on the start of
// the frame that holds the target, and the reader drops the samples before it.
//
// The header CRC and the seek table CRC are checked, and a frame size that does
// not fit the file is an error. Password-protected files (header format 2) fail
// with an error that wraps [media.ErrUnsupported].
//
// With random access the demuxer also reads the tags at the end of the file as
// file metadata. Forward-only input reads the same packets, without the
// trailing tags and without seeking. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
//
// The muxer needs the frame sizes before it writes the seek table. It streams
// the frames only to a destination that seeks, with a declared frame count.
// Otherwise it keeps the encoded frames in memory until Finish.
//
// Probing reads the first 22 bytes and checks the header CRC. Opening reads
// the header, then the whole seek table (4 bytes per frame, about one frame
// a second) and its CRC, so the cost depends on the audio length and so on
// the file size. With random access and unless [media.MetadataNone] is set
// it also reads the APE footer, the ID3v1 tag and the whole APE item area at
// the end of the file (16 MiB at most, cover art included);
// [media.MetadataTextOnly] drops the pictures after reading them.
// [media.StreamLengther] returns the header's count and reads nothing.
// Forward-only input reads the header and seek table and no tags.
package tta
