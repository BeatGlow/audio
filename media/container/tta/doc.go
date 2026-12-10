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
package tta
