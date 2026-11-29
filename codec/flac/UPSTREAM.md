# FLAC decoder fork

The frame decoder in `internal/flac` comes from go-flac v1.5.0 at
`670dbf3e0d614d09c4644f3138ab53385eab6bfa`. It keeps the upstream frame parser,
Rice decoder, and the integer kernels used by decoding. Those kernels
originated in the same author's MIT-licensed SIMD library.
[Upstream source and provenance](https://github.com/tphakala/go-flac/tree/670dbf3e0d614d09c4644f3138ab53385eab6bfa) and [MIT license](LICENSE.md)

The fork uses word-sized bit refills and combines the frame CRC across input
buffer ranges. It returns decoded channel slices directly to waveform analysis.
NEON and SSSE3 unpack byte-aligned 16- and 24-bit verbatim samples. The decoder
uses Go for other CPU targets, unsupported instructions, partial vectors, and
unaligned subframes.
