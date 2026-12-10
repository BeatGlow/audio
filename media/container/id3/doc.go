// Package id3 reads the ID3v2 tags in front of audio files.
//
// The container recognizes up to eight stacked leading ID3v2 tags, reads them
// into file-level metadata, and opens the rest of the input through
// [media.DemuxOptions.Open], so a tag can lead any container whose package is
// imported. It forwards the inner demuxer through [media.Unwrapper], so seeking
// and the inner container's own metadata stay reachable. Packet offsets count
// from the start of the input, tags included.
//
// Tags of the payload take precedence over the leading tags. A payload that does
// not start at an MP3 frame but has one within the first 4 KiB, such as audio
// after padding, is still found.
//
// The AAC, AC-3, AIFF, APE, ASF, DSDIFF, DSF, DTS, FLAC, MP3, TTA, TrueHD, WAVE
// and WavPack containers import this package, so a leading tag works when only
// one of them is imported. CAF, Matroska, MP4, Ogg, SACD and audio CD do not,
// and need this package or media/container/all imported. Tags after the audio
// belong to the containers.
package id3
