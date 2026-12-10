// Package vorbis decodes and encodes Vorbis.
//
// [media.Stream.Config] holds the three header packets (identification, comment
// and setup) in Xiph lacing, as Matroska stores them in CodecPrivate. [Config]
// and [Headers] convert between that form and the packets, so a container
// translates its own wrapping. A packet is one audio packet, and
// [media.Stream.TimeBase] is the sampling rate.
//
// The decoder emits [audio.Buffer] of int32 holding signed 16-bit samples, in
// the speaker order of the Vorbis I specification for up to eight channels. It
// emits nothing for the first packet after it opens or resets, which only primes
// the overlap. It does not trim: the container's end granule or padding says how
// much of the last packet counts. Decoding starts cleanly at a seek target after
// one long block of pre-roll, which [media.PreRoller] reports. A decode error is
// not terminal.
//
// The encoder takes [audio.Buffer] of float32 with 1 to 8 channels, in any plane
// order that holds the speakers of the Vorbis layout for the channel count. It
// writes one fixed block size of 1024 samples, and [Codec.Quality] selects the
// bit rate. The first packet only primes the overlap and lasts zero ticks. Each
// later packet lasts 512 ticks, and [media.Packet.End] is the Ogg granule
// position. The last packet's [media.Packet.TrimEnd] drops the padding after the
// input. After [media.PacketEncoder.Flush], [media.Stream.Frames] is the number
// of input frames. [media.Stream.Config] holds a comment header written from the
// metadata in [media.EncodeOptions], without artwork. [media.Stream.Metadata]
// holds the metadata itself so that a container can write a full header.
package vorbis
