// Package codec opens native decoders for supported audio files and streams.
//
// Use [OpenBlocks] to decode one planar PCM block at a time. The block borrows
// the decoder's buffers. Use or copy it before the next read, seek, or close.
// [FrameCounter] and [FrameSeeker] describe optional decoder capabilities.
// The caller owns the input.
//
// Use [ReadMetadata] on a seekable file to read tags without decoding audio.
// Use [OpenBlocksWithMetadata] to read metadata and PCM through one decoder,
// including ICY updates on supported HTTP audio streams. The shared keys in
// [github.com/BeatGlow/audio/tag] and the methods on [Metadata] expose common
// fields. [Metadata.SourceTags] retains native fields and values, including
// track or disc totals when stored with the number.
package codec
