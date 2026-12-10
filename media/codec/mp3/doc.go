// Package mp3 decodes and encodes MP3.
//
// [media.Stream.Config] is empty. A packet is one MPEG audio frame as stored in
// an .mp3 file, with its 4-byte header and its CRC if it has one.
// [media.Stream.Format] carries the sample rate and the mono or stereo layout,
// and [media.Stream.TimeBase] is the sample rate.
//
// The decoder handles MPEG-1, MPEG-2 and MPEG-2.5 and emits [audio.Buffer] of
// float32. It keeps the bit reservoir between packets, so [media.PreRoller] asks
// for twelve frames of pre-roll and the output after a seek equals that of a
// continuous decode.
//
// The encoder takes [audio.Buffer] of float32 from -1 to 1, mono or stereo at
// 44.1 or 48 kHz, and emits constant-bitrate MPEG-1 frames. [Codec.BitrateKbps]
// selects the bitrate. [media.Stream.PreSkip] is 1057, the encoder and decoder
// delay, and [media.Stream.Frames] is the exact input length.
package mp3
