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
//
// Probing reads the first 42 bytes (signature and STREAMINFO block). Opening
// walks the metadata block headers (4 bytes each, at most 4096) and reads
// the Vorbis comment (1 MiB at most) and SEEKTABLE (4 MiB at most) bodies in
// full; the seek table grows with the audio length. Unless
// [media.MetadataNone] is set it walks the blocks a second time and reads
// the Vorbis comments again, and for pictures only the type, MIME type,
// description and size fields, so [media.MetadataTextOnly] drops the picture
// entries without reading less. The frames are not read.
// [media.StreamLengther] returns the STREAMINFO count without reading. When
// STREAMINFO has none it reads the whole file once to index the frames,
// which grows with the file size. [media.Probe] does not call it, so a probe
// of such a file reports the length as [media.NoTime]. Forward-only input reads the metadata
// blocks from the start, buffers picture blocks only for [media.MetadataAll]
// and has no length.
package flac
