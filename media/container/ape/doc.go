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
package ape
