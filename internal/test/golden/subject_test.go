package golden_test

import (
	"context"
	"io"
)

// This file is the boundary between the golden cases and the API under test.
// Nothing here or in the cases may mention a public decoding or encoding type.

// sampleType selects the PCM type requested from a decoder.
type sampleType int

const (
	nativeSamples sampleType = iota // The type matching the native encoding.
	float32Samples
	int16Samples
)

// source is one decoder input. A file path takes precedence over data.
type source struct {
	data        []byte
	file        string // Opened as an *os.File, for inputs identified by name.
	forwardOnly bool   // Hide every interface except io.Reader.
}

type openOptions struct {
	samples     sampleType
	rate        *int
	track       *int
	icyInterval *int
	icyStation  string
	packetLimit *int
	nilContext  bool
}

type pcmFormat struct {
	rate     int
	layout   []string
	kind     string // "signed", "unsigned" or "float"
	bits     int
	channels int // Used to pick a standard layout when encoding.
}

type description struct {
	format      pcmFormat
	decoder     string // Registered format name.
	canSeek     bool
	frameCount  int64
	hasCount    bool
	canCount    bool
	durationNS  int64
	hasDuration bool
}

// block holds PCM copied out of a decoder.
type block struct {
	frames int
	data   []byte      // Interleaved little-endian samples in the stream type.
	values [][]float64 // Per channel values, only for floating point samples.
}

type tagField struct {
	namespace, name, qualifier string
	values, normalized         []string
	hasNormalized              bool
	language                   string
	locale                     uint32
	scope, key                 string
}

type artwork struct {
	mime, role, description string
	size                    int64
	content                 []byte
	err                     string
}

type metadata struct {
	tags      []tagField
	artwork   []artwork
	canonical [][2]string // Normalized lookups with a nonempty result.
}

type update struct {
	frame    int64
	exact    bool
	metadata metadata
}

type stream interface {
	describe() description
	// read fills at most frames frames and reports how many arrived.
	read(frames int) (block, error)
	// next consumes one decoder-sized block.
	next() (block, error)
	seek(frame int64) error
	metadata() metadata
	updates() []update
	close() error
}

// encoderProfile names one registered output format.
type encoderProfile struct {
	name       string
	extensions []string
}

type encodeOptions struct {
	frames     *int64
	metadata   *metadata
	strict     bool
	nilContext bool
}

type encoder interface {
	// write sends frames of full scale signed 32-bit planar input, converted
	// to the encoder's PCM format.
	write(planes [][]int32) (int, error)
	close() error
	abort() error
}

// packetStream describes codec packets that have no container of their own.
type packetStream struct {
	codec   string // "alac", "opus" or "dts"
	config  []byte
	packets [][]byte
	data    []byte // Unframed elementary data, split by the subject.
	frames  int64  // Total presentation frames, when the codec needs it.
}

type subject interface {
	open(ctx context.Context, in source, options openOptions) (stream, error)
	// openPackets opens packet fixtures and may wrap them as required.
	openPackets(ctx context.Context, packets packetStream) (stream, error)
	// inspect reads the encoded codec name and rate without decoding.
	inspect(in source) (codec string, rate int)
	readMetadata(ctx context.Context, data []byte) (metadata, error)
	encoders() []encoderProfile
	newEncoder(ctx context.Context, profile string, dst io.Writer, format pcmFormat, options encodeOptions) (encoder, error)
	// errorClasses lists the API-neutral names of the sentinel errors err matches.
	errorClasses(err error) string
}
