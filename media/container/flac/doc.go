// Package flac reads and writes native FLAC files.
//
// STREAMINFO becomes [media.Stream.Config] and the length of the stream. The
// channel layout follows the WAVEFORMATEXTENSIBLE_CHANNEL_MASK and
// BEATGLOW_CHANNEL_LAYOUT comments. Vorbis comments and pictures become file
// metadata. The demuxer finds frames without a length field and accepts one when
// the CRC-16 of the frame before it checks out, as RFC 9639 advises.
//
// Input with random access seeks exactly. A SEEKTABLE gives the landing frames
// when its points agree with the frame headers. Otherwise the first seek scans
// the file once and keeps an index of frame offsets. Forward-only input reads
// without seeking or counting frames beyond STREAMINFO.
//
// With a destination that seeks, the muxer writes the final STREAMINFO at
// Finish, with the length, frame sizes and MD5 checksum from the encoder's final
// [media.Stream]. Forward-only output keeps the STREAMINFO it started with,
// which has the declared length and no checksum. A leading ID3v2 tag is read
// through [github.com/BeatGlow/audio/media/container/id3].
package flac
