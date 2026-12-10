// Package mp3 reads and writes MPEG audio Layer III files.
//
// The demuxer finds frames by their sync words and yields each as one packet,
// with ticks of one sample. It takes the first frame as a tag when it holds
// Xing, Info or VBRI data, and then reads the audio frame count and, from a LAME
// extension, the encoder delay and padding. The delay becomes
// [media.Stream.PreSkip] and the padding becomes [media.Packet.TrimEnd], spread
// over the last packets so that no trim exceeds its packet.
// [media.Stream.Frames] is the presented length when the tag gives one.
//
// Once frames have started, non-audio data such as ID3v1, ID3v2, APE and Lyrics3
// blocks and runs of zero bytes is skipped. Free-format frames are supported.
// [media.Packet.Offset] is the byte offset of the frame.
//
// A random-access input also supports exact seeks. The first seek, or a request
// for the length of a stream whose tag has none, reads the frame headers of the
// whole file into an index. A seek lands on the frame that holds the requested
// sample, and the decoder's pre-roll supplies the bit reservoir.
//
// The muxer writes an ID3v2.4 tag, an Info frame that carries the gapless sample
// count, and the frames. It patches the Info frame at Finish on a seekable
// destination and otherwise needs a declared frame count. A leading ID3v2 tag is
// read through [github.com/BeatGlow/audio/media/container/id3].
package mp3
