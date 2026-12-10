// Package dsd decodes and encodes one-bit DSD audio.
//
// The package handles packed DSD ([ID]) and DST-compressed DSD ([DSTID]). Both
// carry [media.DSDFormat] in [media.Stream.DSD], count ticks in one-bit samples
// ([media.Stream.TimeBase] is the one-bit sample rate), and have an empty
// [media.Stream.Config].
//
// # Packets
//
// A packed DSD packet holds channel-interleaved bytes, one byte per channel in
// layout order, with the earliest bit in the most significant bit. That is the
// layout of [media.DSDSource], so native DSD needs no decoder.
// [media.Packet.PTS] is the index of the packet's first one-bit sample, and
// [media.Packet.Duration] is its number of one-bit samples per channel.
// Containers that store DSD another way, such as DSF, convert it to this form.
//
// A DST packet is one DST frame, which expands to 1/75 second of DSD64.
// [media.Packet.Duration] is the number of one-bit samples per channel the frame
// expands to. Frames do not depend on each other, so decoding needs no earlier
// frame after a seek. A packet with no data stands for a missing frame and
// decodes as silence.
//
// # Decoding
//
// Both decoders emit 64-bit float PCM. The output rate is [Codec.PCMRateHz], or
// 88.2 kHz for a one-bit rate that is a multiple of 44.1 kHz and 96 kHz for a
// multiple of 48 kHz. Both codecs implement [media.RateDecoder], so a reader
// with a sample rate filters straight to it instead of resampling. DST
// implements [media.DSDExpander], so [media.NewDSDSource] reads a DST stream
// natively.
//
// After a seek, the first packet's [media.Packet.PTS] tells the decoder where
// the stream resumes, and [media.PreRoller] gives the span before the target
// that the filter needs for exact output.
//
// # Encoding
//
// [Codec.Multiple] ([DSD64], 128, 256, 512 or 1024) selects the DSD multiple of 44.1
// or 48 kHz, chosen from the PCM rate. The encoder emits packed DSD packets of
// 4096 bytes per channel. There is no DST encoder.
package dsd
