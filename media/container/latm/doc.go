// Package latm reads AAC carried as LATM in a LOAS stream, as in DVB and IP
// radio, and standalone .loas and .latm files.
//
// [Decoder] is the sync layer and the multiplex layer of ISO/IEC 14496-3
// subpart 1, section 1.7: it takes LOAS bytes, such as the payloads of MPEG-TS
// packets, and returns AAC access units with the AudioSpecificConfig from the
// StreamMuxConfig. Its methods never block and never read I/O.
//
// It handles audioMuxVersion 0 and 1, useSameStreamMux 0 and 1, any number of
// sub-frames, otherDataPresent and crcCheckPresent. It supports one program
// and one layer, frameLengthType 0 and allStreamsSameTimeFraming 1. Other
// streams are reported as [media.ErrUnsupported], as is audioMuxVersionA 1.
//
// The container, registered as "loas", yields each access unit as a packet of
// the AAC codec. [media.Stream.Config] is the AudioSpecificConfig and ticks are
// samples at its sampling frequency, 1024 to a frame or 960 when the
// configuration sets frameLengthFlag. A LOAS stream has no index, so the
// demuxer does not seek and does not know the stream's length. It stops with an
// error when the configuration changes in mid-stream.
package latm
