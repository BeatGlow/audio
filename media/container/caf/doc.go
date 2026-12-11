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
//
// Probing reads the 8-byte file header and the first chunk header and its
// 32-byte desc body. Opening walks every chunk header of the file (12 bytes
// each, at most 4096), skipping over the audio, and reads the desc, chan,
// kuki, info and pakt chunks in full (up to 256 MiB each). The pakt table of
// a variable-packet format such as ALAC grows with the audio length, so the
// cost depends on the file size for those formats and not for PCM, G.711 or
// IMA4. The info chunk is read in every mode, and [media.MetadataNone] only
// skips parsing it. CAF has no artwork, so [media.MetadataTextOnly] changes
// nothing, and there is no [media.StreamLengther]. Forward-only input reads
// the chunks up to the start of the data chunk, and a format that needs the
// pakt table fails with [media.ErrSeekRequired].
package caf
