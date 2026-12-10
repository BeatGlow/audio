// Package caf reads and writes Apple Core Audio Format files.
//
// The format is described in Apple's Core Audio Format Specification 1.0. A file
// holds one stream. The container maps ALAC, the "pcm-*" IDs, A-law, mu-law and
// IMA4 without importing any codec package. Every "pcm-*" ID maps from lpcm except
// "pcm-u8": lpcm has flags for float and little-endian only, so 8-bit samples are
// signed.
//
// A file in another format, such as AAC, opens so that Probe reports it, and
// reading its packets returns [media.ErrUnsupported].
//
// [media.Stream.PreSkip] (priming frames) and [media.Stream.Frames] (valid
// frames) come from the packet table. ALAC seeks to the packet that holds a
// frame, and uncompressed PCM seeks to any frame.
//
// A "data" chunk with size -1 runs to the end of the file, as a recorder leaves
// it while the file is still being written. Files whose packets have no fixed
// size need their packet table, which such a recorder writes last, so only
// fixed-size formats (PCM, A-law, mu-law and IMA4) can be read from forward-only
// input or from a file that ends in an unfinished data chunk.
//
// Any destination works for writing. Variable-size packets cannot stream, so the
// muxer holds that audio in memory until Finish.
package caf
