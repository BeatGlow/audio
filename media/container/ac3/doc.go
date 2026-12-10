// Package ac3 reads standalone AC-3 and E-AC-3 streams.
//
// A standalone stream is a bare run of syncframes with no header, index or
// length, so the demuxer reads forward only. It does not seek and does not know
// the stream's length, and it accepts any input, random access or not.
//
// The first syncframe decides the codec. An AC-3 packet is one syncframe. An
// E-AC-3 packet is an independent syncframe together with the dependent
// syncframes that follow it, up to 64 syncframes. Ticks are samples at the
// stream's rate, and a packet lasts the independent syncframe's blocks of 256
// samples. The packets keep their CRC words, so the codec checks them.
//
// [media.Stream.Format] carries the channel layout the decoder reports, which
// the demuxer takes from the first packet. Opening fails with an error that
// matches [media.ErrUnsupported] when the first syncframe is one the decoder
// cannot handle, such as bsid 9 or 10, an additional E-AC-3 substream, or a
// dependent substream that starts the stream. A CRC error in the first packet
// fails the open. Later problems surface from ReadPacket or from the decoder,
// after every packet before them.
//
// The demuxer does not parse ID3 itself. The package imports
// [github.com/BeatGlow/audio/media/container/id3], which skips leading ID3v2
// tags and reports them as metadata.
package ac3
