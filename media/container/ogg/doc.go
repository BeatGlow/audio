// Package ogg reads and writes Ogg files.
//
// The demuxer follows the logical streams of an Ogg file, as RFC 3533 defines
// them, and hands out the packets of the first audio stream of each link. A
// chained file gives a new stream for each link, so every link plays, and the
// demuxer's streams grow as it reaches each link. FLAC (the Ogg FLAC mapping of
// RFC 9639 section 10.1), Opus (RFC 7845) and Vorbis are recognized, and a link
// that groups several logical streams exposes the first one a mapping
// recognizes.
//
// Input with random access seeks exactly and counts frames. The first seek or
// count scans the page headers of the link once and keeps an index. Each link
// has its own index, so seeking and counting work in any link the demuxer has
// reached. Forward-only input reads without either.
//
// Vorbis comments and pictures become the metadata of each link, in
// [media.Stream.Metadata]. The metadata of the first link is also the file-level
// metadata.
//
// The muxer writes one stream as one link and needs no seeking.
package ogg
