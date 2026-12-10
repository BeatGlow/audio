// Package aac reads and writes ADTS AAC streams.
//
// The demuxer yields each frame's raw access unit without the ADTS header or its
// CRC field, and builds the MPEG-4 AudioSpecificConfig for [media.Stream.Config]
// from the first header. Ticks are samples at the header's sampling rate, 1024
// to a frame. ADTS has no index, so the demuxer does not seek and does not know
// the stream's length. ADTS carries no priming or padding.
//
// Only AAC-LC with one raw data block per frame and one to six channels is
// supported. The CRC field of a protected frame is skipped, not verified.
//
// The muxer writes a leading ID3v2 tag when there is metadata, then a CRC-free
// frame header and access unit for each packet. It writes to any destination. A
// leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
package aac
