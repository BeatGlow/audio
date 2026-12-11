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
//
// Probing reads the first 12 bytes and then reads chunk by chunk through the
// first 64 KiB, up to the data chunk header. Opening reads the same way from
// the start, with no limit but 64 MiB, so every chunk before the data chunk
// is read through, including a large LIST or id3 chunk. With random access
// it also finds the smpl chunk if it follows the audio and, unless
// [media.MetadataNone] is set, walks every chunk header of the file (at most
// 4096) and reads the LIST INFO and ID3 chunks in full, including those
// after the audio. Only the start of each ID3 picture frame is read, so
// [media.MetadataTextOnly] drops the picture entries without reading less.
// The cost depends on the number of chunks and the tag sizes, not on the
// audio length. There is no [media.StreamLengther], because the data chunk
// size gives the length. Forward-only input reads the tags that precede the
// audio as it passes them, unless [media.MetadataNone] is set.
package wave
