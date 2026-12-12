package media

import (
	"bytes"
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
//
// Probe checks ctx before each read of the input. As with [NewReader], a read
// already blocked in r returns only when r returns, so pass an input bound to
// ctx when it can stall.
//
// A recognized file that holds no audio yet, such as one still being written
// or copied, reports [ErrNoAudio]. A header cut short reports
// io.ErrUnexpectedEOF.
//
// WithICY, WithTrack, WithOpenFile, WithInputName, WithReadLimit,
// WithMetadataMode and WithoutFullScan apply. WithRateHz, WithOutputEncoding,
// WithStream and WithPacketLimit have no effect.
//
// Probe reads no packets and does not call StreamLength, so a stream whose
// header gives no length reports NoTime unless its container can estimate
// one, as for a constant bitrate MP3 file, in which case FramesEstimated is
// set. With WithoutFullScan a container may also estimate where it would
// otherwise leave the length to a full scan. On a seekable input the first
// 64 KiB is read once and small reads are served from a few larger ones,
// because each read can be a round trip on a network share.
func Probe(ctx context.Context, r io.Reader, options ...ReaderOption) (Info, error) {
	if ctx == nil {
		return Info{}, audio.ErrNilContext
	}
	cfg, err := newReaderConfig(options)
	if err != nil {
		return Info{}, err
	}
	return probe(ctx, r, cfg)
}

// ProbeReader is Probe that also returns a reader that yields the input from
// where Probe started.
//
// For a seekable input that is r itself, at its starting position. For a
// forward-only input the reader replays every byte that Probe took from r,
// then continues with r, so nothing of a live stream is lost. The replayed
// bytes are the raw bytes read from r, below any ICY decoding, so the reader
// can go to NewReader with the same WithICY option. The replay is held in
// memory, which WithReadLimit bounds.
//
// The reader is not nil when r is not nil and ctx is valid, even when err is
// not nil, so the caller can still use the input.
func ProbeReader(ctx context.Context, r io.Reader, options ...ReaderOption) (Info, io.Reader, error) {
	if ctx == nil {
		return Info{}, nil, audio.ErrNilContext
	}
	cfg, err := newReaderConfig(options)
	if err != nil {
		return Info{}, r, err
	}
	if isRandomAccess(ctx, r, cfg) {
		info, err := probe(ctx, r, cfg)
		return info, r, err
	}
	rec := &recorder{r: r}
	info, err := probe(ctx, rec, cfg)
	return info, io.MultiReader(bytes.NewReader(rec.buf), r), err
}

// recorder keeps the bytes read from r.
type recorder struct {
	r   io.Reader
	buf []byte
}

func (c *recorder) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.buf = append(c.buf, p[:n]...)
	return n, err
}

func probe(ctx context.Context, r io.Reader, cfg readerConfig) (Info, error) {
	cfg.describe, cfg.cacheReads = true, true
	if seeker, ok := r.(io.Seeker); ok && isRandomAccess(ctx, r, cfg) {
		// The reader owns the position of a seek-only input while it works.
		if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			defer func() { _, _ = seeker.Seek(start, io.SeekStart) }()
		}
	}
	op, err := open(ctx, r, cfg)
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
