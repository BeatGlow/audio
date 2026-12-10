package media

import (
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// Codec identifies a codec implementation.
type Codec interface {
	ID() CodecID
}

// DecodeCodec decodes a codec's packets.
type DecodeCodec interface {
	Codec
	NewDecoder(ctx context.Context, s Stream) (PacketDecoder, error)
}

// PacketDecoder turns packets into PCM.
type PacketDecoder interface {
	PCMFormat() audio.Format

	// Decode emits zero or more blocks of an audio.Buffer type. Each block
	// stays valid until the next Decode, Flush, Reset or Close call, so a
	// decoder that emits several blocks in one call gives each its own
	// storage. Emitting nothing is normal while a decoder primes.
	Decode(p Packet, emit func(audio.Block) error) error

	// Flush emits what the decoder holds back at the end of the stream.
	Flush(emit func(audio.Block) error) error

	Reset() error // After a seek.
	Close() error
}

// RateDecoder is an optional DecodeCodec capability for a codec that can
// produce PCM at a chosen rate more exactly than a general resampler, as DSD
// does by filtering straight to it. When the reader has a sample rate
// (WithRateHz) and the stream's codec implements it, the reader opens
// the decoder with NewDecoderAt and does not resample. NewDecoderAt fails
// with audio.ErrUnsupportedSampleRate for a rate the codec cannot reach.
type RateDecoder interface {
	DecodeCodec
	NewDecoderAt(ctx context.Context, s Stream, rateHz int) (PacketDecoder, error)
}

// DSDExpander is an optional Codec capability for a one-bit codec whose
// packets are not canonical DSD bytes, such as DST. NewDSDSource uses it to
// read the stream natively.
type DSDExpander interface {
	Codec

	// ExpandDSD appends the canonical DSD bytes of one packet of s to dst
	// and returns the result: bytes interleaved by channel with the earliest
	// bit first, as DSDSource reads them. An empty packet stands for
	// a missing unit and expands to DSD silence.
	ExpandDSD(dst []byte, s Stream, p Packet) ([]byte, error)
}

// PreRoller is an optional PacketDecoder capability. PreRoll is how far
// before a seek target decoding must start, in ticks.
type PreRoller interface {
	PreRoll() int64
}

// EncodeCodec encodes PCM into a codec's packets.
type EncodeCodec interface {
	Codec
	NewEncoder(ctx context.Context, pcm audio.Format, o EncodeOptions) (PacketEncoder, error)
}

// EncodeOptions configures an encoder.
type EncodeOptions struct {
	Frames      int64 // Exact input length in frames, if FramesKnown.
	FramesKnown bool
	Metadata    tag.Metadata
	Strict      bool

	// FinalConfig reports that the muxer writes the stream's final Config
	// back into the file at Finish. An encoder can skip totals that only
	// such a rewrite stores, such as the FLAC MD5 signature.
	FinalConfig bool
}

// PacketEncoder turns PCM into packets. Packet data passed to emit is valid
// only during the call.
type PacketEncoder interface {
	// Stream describes the output. After Flush it includes final totals.
	Stream() Stream

	Encode(pcm audio.Block, emit func(Packet) error) error
	Flush(emit func(Packet) error) error
	Close() error
}

// NativeStream is a stream as named by its container.
type NativeStream struct {
	ID      string
	Headers [][]byte // Header packets read so far.
	Format  audio.Format
	Delay   int64 // Container timing, such as Matroska CodecDelay, in ticks.
}

// Match is the answer of a mapping to a native stream.
type Match uint8

const (
	NoMatch  Match = iota
	NeedMore       // Read another header packet and ask again.
	Matched
)

// Mapping translates between a container's codec naming and Stream.
type Mapping interface {
	Container() string
	Codec() CodecID
	Identify(NativeStream) (Stream, Match)

	// Describe gives the native form and the order of stored planes, as
	// indexes into the stream's layout.
	Describe(Stream) (native NativeStream, planes []int, err error)
}
