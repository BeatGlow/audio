// Package aac decodes and encodes AAC.
//
// [media.Stream.Config] is the MPEG-4 AudioSpecificConfig. A packet is one raw
// access unit without a transport header, so one codec serves ADTS, MP4 and
// Matroska. [media.Stream.TimeBase] is the sampling rate of the configuration
// (the core rate for HE-AAC), and a packet lasts 1024 ticks.
//
// The decoder handles AAC-LC, HE-AAC and HE-AAC v2 and emits [audio.Buffer] of
// float32. SBR doubles the output rate unless the configuration asks for
// downsampled output, so take the rate from [media.PacketDecoder.PCMFormat]. A
// mono configuration with SBR and no PS signalling decodes to two channels. When
// SBR is signalled only inside the access units (implicit SBR), pass a few
// leading packets to [ResolveConfig] and open the decoder with the configuration
// it returns. Otherwise the stream decodes as AAC-LC and fails with an
// unsupported error at the first SBR payload.
//
// The encoder writes AAC-LC from [audio.Buffer] of float32 in mono or stereo.
package aac
