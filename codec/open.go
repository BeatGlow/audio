package codec

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/audiocodec"
)

// BlockDecoder pulls borrowed planar PCM on the caller's goroutine.
type BlockDecoder = audiocodec.BlockDecoder

// Decoder provides PCM blocks, metadata snapshots, and metadata updates.
type Decoder = audiocodec.Decoder

// Block contains the borrowed PCM planes for one read.
type Block = audiocodec.Block

// PCMFormat describes the output rate, channel order, and PCM encoding.
type PCMFormat = audiocodec.PCMFormat

// FrameCounter and FrameSeeker describe optional block decoder capabilities.
type (
	FrameCounter = audiocodec.FrameCounter
	FrameSeeker  = audiocodec.FrameSeeker
)

// ErrUnsupportedFormat means no decoder recognizes the input.
var ErrUnsupportedFormat = audiocodec.ErrUnsupportedFormat

// ErrSeekRequired means the container requires a seekable input.
var ErrSeekRequired = audiocodec.ErrSeekRequired

// ErrUnsupportedSampleRate means the decoder cannot provide the requested rate.
var ErrUnsupportedSampleRate = errors.New("unsupported sample rate")

type openOptions struct {
	rate     int
	resample bool
	metadata audiocodec.MetadataOptions
}

// Option configures Open.
type Option func(*openOptions) error

// WithSampleRate requires output at rate Hz. A codec with a fixed decoded
// sample rate accepts a different rate only with WithResampling.
func WithSampleRate(rate int) Option {
	return func(o *openOptions) error {
		if rate <= 0 {
			return fmt.Errorf("%w: %d Hz", ErrUnsupportedSampleRate, rate)
		}
		o.rate = rate
		return nil
	}
}

// WithResampling allows Open to convert to the rate set by WithSampleRate
// when the backing decoder cannot provide it directly. Converted decoders
// report frame counts, metadata positions, and seeks at the output rate.
// Without a requested rate this option has no effect.
func WithResampling() Option {
	return func(o *openOptions) error {
		o.resample = true
		return nil
	}
}

// WithICY configures the metadata records interleaved into an HTTP audio stream.
func WithICY(interval int, stationName string) Option {
	return func(o *openOptions) error {
		if interval <= 0 {
			return errors.New("ICY metadata interval must be positive")
		}
		o.metadata = audiocodec.MetadataOptions{ICYInterval: interval, ICYStationName: stationName}
		return nil
	}
}

// Open selects a block decoder at the current input position. The input
// remains caller-owned. AIFF, MP4, and Matroska require a seekable input.
func Open(ctx context.Context, r io.Reader, options ...Option) (Decoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var opts openOptions
	for _, option := range options {
		if option == nil {
			return nil, errors.New("nil codec option")
		}
		if err := option(&opts); err != nil {
			return nil, err
		}
	}
	fallback := func(ctx context.Context, r io.Reader) (BlockDecoder, error) {
		return openTracker(ctx, r, opts.rate, opts.resample)
	}
	decoder, err := audiocodec.OpenWithMetadata(ctx, r, opts.metadata, fallback)
	if err != nil {
		return nil, err
	}
	if actual := decoder.PCMFormat().RateHz; opts.rate != 0 && actual != opts.rate {
		if opts.resample {
			converted, err := resampleDecoder(ctx, decoder, opts.rate)
			if err == nil {
				return converted, nil
			}
			err = fmt.Errorf("%w: %d Hz to %d Hz: %w", ErrUnsupportedSampleRate, actual, opts.rate, err)
			return nil, errors.Join(err, decoder.Close())
		}
		err := fmt.Errorf("%w: requested %d Hz, decoder outputs %d Hz", ErrUnsupportedSampleRate, opts.rate, actual)
		return nil, errors.Join(err, decoder.Close())
	}
	return decoder, nil
}

type (
	Artwork        = audiocodec.Artwork
	ArtworkRole    = audiocodec.ArtworkRole
	Metadata       = audiocodec.Metadata
	MetadataUpdate = audiocodec.MetadataUpdate
	SourceFormat   = audiocodec.SourceFormat
	SourceTag      = audiocodec.SourceTag
	TagScope       = audiocodec.TagScope
)

const (
	ArtworkOther   = audiocodec.ArtworkOther
	ArtworkFront   = audiocodec.ArtworkFront
	ArtworkBack    = audiocodec.ArtworkBack
	TagScopeFile   = audiocodec.TagScopeFile
	TagScopeTrack  = audiocodec.TagScopeTrack
	TagScopeAlbum  = audiocodec.TagScopeAlbum
	TagScopeStream = audiocodec.TagScopeStream
)

const (
	CodecFLAC = audiocodec.CodecFLAC
	CodecPCM  = audiocodec.CodecPCM
	CodecMP3  = audiocodec.CodecMP3
	CodecAAC  = audiocodec.CodecAAC
	CodecALAC = audiocodec.CodecALAC
)

// ReadMetadata reads file tags and artwork without decoding PCM.
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (Metadata, error) {
	return audiocodec.ReadMetadata(ctx, src, size)
}

// ReadSourceFormat inspects the file header and restores a seekable input's
// position. It consumes up to 64 KiB from a sequential input.
func ReadSourceFormat(r io.Reader) SourceFormat {
	return audiocodec.ReadSourceFormat(r)
}
