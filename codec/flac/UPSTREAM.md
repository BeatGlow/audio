# FLAC references

BeatGlow implements FLAC frames and metadata from
[RFC 9639](https://www.rfc-editor.org/rfc/rfc9639.html). Native streams,
Ogg packets, and Matroska packets use the same frame decoder. Ogg uses the
[Xiph FLAC mapping 1.0](https://xiph.org/flac/ogg_mapping.html).

Independent tests use [mewkiz/flac](https://github.com/mewkiz/flac) to generate
fixtures and inspect streams. The codec does not import it. The
[RFC-cited decoder testbench](https://github.com/ietf-wg-cellar/flac-test-files)
provides additional PCM checksum and frame-count references.

Earlier revisions used a frame decoder forked from
[go-flac v1.5.0](https://github.com/tphakala/go-flac/tree/670dbf3e0d614d09c4644f3138ab53385eab6bfa).
Its [MIT license](LICENSE.md) is retained for those revisions. The shared
checksum primitives have [their own attribution](../../internal/crc/LICENSE).
