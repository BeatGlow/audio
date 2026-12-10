// Package wave reads and writes RIFF, RF64 and BW64 WAVE files.
//
// The demuxer yields the data chunk as packets of whole frames, with ticks of
// one frame. A random-access input also supports exact frame seeks. A
// forward-only input reads the tags that precede the audio. The muxer writes the
// fmt, fact and ID3 chunks and patches the sizes when the destination can seek
// or when the frame count is declared. A leading ID3v2 tag is read through
// [github.com/BeatGlow/audio/media/container/id3].
//
// The smpl chunk's unity note and loops go to [media.Stream.Sampler]. A
// forward-only input reads a smpl chunk that precedes the audio.
//
// The container holds the codecs pcm-u8, pcm-s16le, pcm-s24le, pcm-s32le,
// pcm-f32le, pcm-f64le, alaw and mulaw. [Container.Signature] selects the file
// signature when writing.
package wave
