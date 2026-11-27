// Package codec opens native audio decoders and defines their PCM contract.
package codec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio/codec/alac"
	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	core "github.com/BeatGlow/audio/internal/flac"
)

// Decoder reads one pass of signed, right-justified PCM at its decoded bit depth.
// A decoder is used by one goroutine at a time.
type Decoder interface {
	// Format reports the channel count and decoded PCM sample depth.
	Format() (channels, bitsPerSample int)

	// Decode calls consume synchronously for each block. Each block has
	// one slice per channel, all with the same sample count. The slices are
	// read-only and valid only during the call. Decode uses Open's context.
	Decode(consume func(channels [][]int32)) error
}

// ErrUnsupportedFormat means no codec recognizes the input format.
var ErrUnsupportedFormat = errors.New("unsupported audio codec format")

// Open selects a native FLAC, MP3, WAVE, or ALAC decoder from the input.
// ALAC requires an io.ReadSeeker positioned at the start of the MP4 file.
// MP3 probing uses the first 64 KiB. Seekable sources that support ReadAt
// can skip a larger leading ID3 tag. The caller owns r and
// must keep it open until decoding finishes.
func Open(ctx context.Context, r io.Reader) (Decoder, error) {
	return openNative(ctx, r)
}

type nativeDecoder interface {
	Decoder
	BlockDecoder
}

func openNative(ctx context.Context, r io.Reader) (nativeDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stream := bufio.NewReaderSize(probeReader{ctx: ctx, reader: r}, len(core.Signature))
	header, err := stream.Peek(len(core.Signature))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		if len(header) != 0 && errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	var decoder nativeDecoder
	switch string(header) {
	case core.Signature:
		decoder, err = flac.Open(ctx, stream)
	case "RIFF", "RF64", "BW64":
		decoder, err = openWave(ctx, stream)
	default:
		tagged := string(header[:3]) == "ID3"
		if length, _ := mp3.FrameFormat(header); tagged || length != 0 {
			decoder, err = openMP3(ctx, r, stream, tagged)
			break
		}
		prefix, peekErr := stream.Peek(8)
		switch {
		case peekErr != nil && !errors.Is(peekErr, io.EOF):
			return nil, peekErr
		case mp4.Sniff(prefix):
			decoder, err = openALAC(ctx, r)
		default:
			return nil, ErrUnsupportedFormat
		}
	}
	if err != nil {
		return nil, err
	}
	return decoder, nil
}

func openALAC(ctx context.Context, input io.Reader) (*alac.Decoder, error) {
	// Pass the original reader so ALAC can seek from the start of the MP4.
	decoder, err := alac.Open(ctx, input)
	if errors.Is(err, mp4.ErrNoALACTrack) {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
	}
	return decoder, err
}

func openWave(ctx context.Context, stream *bufio.Reader) (*wave.Decoder, error) {
	header, err := stream.Peek(12)
	if err != nil || !wave.Sniff(header) {
		return nil, probeError(ctx, err)
	}
	return wave.Open(ctx, stream)
}

const maxMP3Probe = 64 << 10

func openMP3(ctx context.Context, input io.Reader, stream *bufio.Reader, tagged bool) (*mp3.Decoder, error) {
	var offset int64
	if tagged {
		header, err := stream.Peek(mp3.ID3HeaderSize)
		if err != nil {
			return nil, probeError(ctx, err)
		}
		var ok bool
		offset, ok = mp3.ID3v2Size(header)
		if !ok {
			return nil, ErrUnsupportedFormat
		}
		if source, ok := input.(readSeekerAt); ok {
			if position, err := source.Seek(0, io.SeekCurrent); err == nil {
				return openTaggedMP3(ctx, source, position-int64(stream.Buffered()), offset)
			}
		}
	}
	stream = bufio.NewReaderSize(stream, maxMP3Probe)
	rate, err := mp3.Probe(mp3Probe{stream}, maxMP3Probe, offset)
	if err != nil || rate == 0 {
		return nil, probeError(ctx, err)
	}
	return mp3.Open(ctx, stream)
}

type readSeekerAt interface {
	io.ReadSeeker
	io.ReaderAt
}

func openTaggedMP3(ctx context.Context, source readSeekerAt, start, offset int64) (*mp3.Decoder, error) {
	if start < 0 || start > math.MaxInt64-offset {
		return nil, ErrUnsupportedFormat
	}
	frameStart := start + offset
	// Probe reads at most two headers. ReadAt detects EOF without a size
	// lookup and avoids reading the bytes occupied by the tag.
	rate, err := mp3.Probe(source, math.MaxInt64, frameStart)
	if err != nil || rate == 0 {
		return nil, probeError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := source.Seek(frameStart, io.SeekStart); err != nil {
		return nil, err
	}
	return mp3.Open(ctx, source)
}

type mp3Probe struct{ *bufio.Reader }

func (p mp3Probe) ReadAt(dst []byte, offset int64) (int, error) {
	// mp3.Probe bounds the offset and read size to the lookahead buffer.
	prefix, err := p.Peek(int(offset) + len(dst))
	if err != nil {
		return 0, err
	}
	return copy(dst, prefix[offset:]), nil
}

func probeError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return ErrUnsupportedFormat
}

type probeReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r probeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
