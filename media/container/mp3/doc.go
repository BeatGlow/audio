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
// A probe reads one buffered 16 KiB block from the first frame and, on
// random-access input, the last 512 bytes, which end the audio before any
// ID3v1, Lyrics3v2 or APEv2 trailer. A tag frame count gives the length. With no
// count, a constant bitrate file gets an estimate from the audio size and the
// bitrate, with [media.Stream.FramesEstimated] set. A variable bitrate file
// without a count is estimated from the sampled frames only when the demuxer is
// opened with NoFullScan; otherwise [media.Stream.Frames] is unknown and a
// request for the length reads every frame header. [media.Probe]
// makes no such request, so it reports the length as [media.NoTime].
//
// A random-access input also supports seeks. By default the first seek reads
// the frame headers of the whole file into an index and lands on the frame that
// holds the requested sample, and the decoder's pre-roll supplies the bit
// reservoir. With NoFullScan a seek goes to the byte position the Xing seek
// table gives, or a linear position without one, and lands on the next frame
// start found within 4 KiB. The landed frame can differ from the target, and
// the packets that follow carry the true byte offsets.
//
// The muxer writes an ID3v2.4 tag, an Info frame that carries the gapless sample
// count, and the frames. It patches the Info frame at Finish on a seekable
// destination and otherwise needs a declared frame count. A leading ID3v2 tag is
// read through [github.com/BeatGlow/audio/media/container/id3].
package mp3
