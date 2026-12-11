// Package ape reads Monkey's Audio files.
//
// [media.Stream.Config] holds the file's descriptor and header bytes, and each
// packet is one frame, so a decoder never needs the file. Ticks are samples,
// [media.Stream.Frames] is the exact length in samples, and every frame is a
// sync point.
//
// Reading needs random access and returns [media.ErrSeekRequired] for
// forward-only input. Seeking lands on the start of the frame that holds the
// target, so a seek is exact once the reader drops the samples before it.
//
// Tags are file-level metadata: the APE tag (version 1 and 2, with cover art)
// and the ID3v1 tag at the end of the file. The stored WAVE or AIFF header gives
// the channel layout. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
//
// Probing reads the 6-byte magic and the header: the 52-byte descriptor and
// 24-byte header, or for versions before 3.98 the 32-byte header and the tag
// trailer at the end of the file. Opening reads the header again, the first
// 4 bytes of the seek table, the stored WAVE or AIFF header and, unless
// [media.MetadataNone] is set, the APE footer, the ID3v1 tag and the whole
// APE item area at the end of the file (up to 16 MiB, cover art included).
// The seek table is read in full only for files over 4 GiB, so the cost
// depends on the file size only there. [media.MetadataTextOnly] drops the
// pictures after reading them. [media.StreamLengther] returns the header's
// count and reads nothing. Forward-only input is described from its first 64
// KiB.
package ape
