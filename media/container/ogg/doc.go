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
//
// Probing reads the first 282 bytes, the page header and its largest lacing
// table. Opening reads the header packets of the first link in full through
// a 64 KiB buffer (8 MiB at most), including the comment header and any
// picture in it, and the first audio page. Chained links after the first are
// not read. The cost does not depend on the file size. The headers are read
// in every mode, so [media.MetadataTextOnly] and [media.MetadataNone] only
// drop what was read. [media.StreamLengther] reads the page header and
// lacing table of every page of the link (27 to 282 bytes each) to find the
// last granule position, which grows with the file size, and reads no packet
// data. [media.Probe] does not call it, so a probe reports the length as
// [media.NoTime]. Forward-only input reads the same headers from the start
// and has no length.
package ogg
