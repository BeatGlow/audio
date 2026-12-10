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
package dsdiff
