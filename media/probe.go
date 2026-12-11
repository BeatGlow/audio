package media

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// ErrReadLimit reports a read that would pass the limit set by
// WithReadLimit.
var ErrReadLimit = errors.New("media: read limit exceeded")

// Info describes what Probe found in an input.
type Info struct {
	Container string // The innermost container, or the sequencer name.
	Streams   []Stream
	Metadata  tag.Metadata // File-level tags.
}

// Probe identifies r and describes its streams without decoding. It uses the
// same order as NewReader: input containers, containers, then sequencers.
//
// A seekable input is left at its starting position, because the reader
// works on a view of it. A forward-only input is consumed. A tracker module
// reports one stream at the default render format.
func Probe(ctx context.Context, r io.Reader) (Info, error) {
	if ctx == nil {
		return Info{}, audio.ErrNilContext
	}
	op, err := open(ctx, r, readerConfig{describe: true})
	if err != nil {
		return Info{}, err
	}
	if op.sequencer != nil {
		module, err := op.sequencer.Load(ctx, op.trackR, op.load)
		if err != nil {
			return Info{}, err
		}
		meta := tag.WithFallback(module.Metadata(), op.lead)
		encoding := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
		if _, ok := module.(FloatModule); ok {
			encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
		}
		info := Info{
			Container: op.name,
			Streams: []Stream{{
				NativeID: op.name,
				Format: audio.Format{
					RateHz:   sequencerDefaultRate,
					Layout:   audio.StereoLayout,
					Encoding: encoding,
				},
				TimeBase: sequencerDefaultRate,
				Frames:   NoTime,
				Metadata: meta,
			}},
			Metadata: meta,
		}
		return info, op.close()
	}
	info := Info{
		Container: op.name,
		Streams:   slices.Clone(op.demux.Streams()),
		Metadata:  fileMetadata(op.demux),
	}
	return info, op.close()
}

// sequencerDefaultRate is the rate a module renders at when none is requested.
const sequencerDefaultRate = 48000

// fileMetadata merges the file-level tags of a demuxer and the demuxers it
// wraps, outermost first.
func fileMetadata(d Demuxer) tag.Metadata {
	var merged tag.Metadata
	for _, source := range capabilities[MetadataSource](d) {
		merged = tag.WithFallback(merged, source.Metadata())
	}
	return merged
}
