// Package dsdiff reads DSDIFF files.
//
// The container holds one stream, either uncompressed DSD or DST. Ticks are
// one-bit samples and [media.Stream.Frames] is the exact sample count.
//
// Uncompressed audio comes as packets of up to 4096 bytes per channel in the
// layout the file stores, which is already the canonical one: bytes interleaved
// by channel with the earliest bit first. A DST stream has one packet for each
// DSTF chunk, which is one frame of 1/75 second, and its [media.Packet.Duration]
// is the number of one-bit samples per channel the frame expands to. Every
// packet is a sync point.
//
// A random-access input also supports seeking, exact for uncompressed audio and
// to the start of the frame for DST, and reads the ID3 chunk as file-level
// metadata. A forward-only input reads the audio only. A leading ID3v2 tag is
// read through [github.com/BeatGlow/audio/media/container/id3].
//
// Probing reads the first 16 bytes. Opening reads the form header and
// top-level chunk headers (12 bytes each) up to the DSD or DST chunk, the
// PROP chunk's property headers and the FS, CMPR and CHNL fields, and for
// DST the FRTE chunk. With random access and unless [media.MetadataNone] is
// set it also walks the top-level chunk headers of the whole file to find
// the ID3 chunk, and reads that tag. Text frames are read in full and only
// the start of each picture frame, so [media.MetadataTextOnly] drops the
// picture entries without reading less. The cost depends on the number of
// chunks and the tag size, not on the audio length. There is no
// [media.StreamLengther], because the length comes from the header.
// Forward-only input reads the same header sequentially and no tags.
package dsdiff
