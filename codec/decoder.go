package codec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/flac"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
)

func openNative(ctx context.Context, r io.Reader) (nativeBlockDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stream := bufio.NewReaderSize(probeReader{
		ctx:    ctx,
		reader: r,
	}, len(flac.Signature))
	header, err := stream.Peek(len(flac.Signature))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		if len(header) != 0 && errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	var decoder nativeBlockDecoder
	switch string(header) {
	case flac.Signature:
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
			return nil, audio.ErrUnsupportedFormat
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
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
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

func openMP3(ctx context.Context, input io.Reader, stream *bufio.Reader, tagged bool) (*mp3.StreamDecoder, error) {
	var offset int64
	if tagged {
		header, err := stream.Peek(mp3.ID3HeaderSize)
		if err != nil {
			return nil, probeError(ctx, err)
		}
		var ok bool
		offset, ok = mp3.LeadingID3v2Size(header)
		if !ok {
			return nil, audio.ErrUnsupportedFormat
		}
		if source, ok := input.(readSeekerAt); ok {
			if position, err := source.Seek(0, io.SeekCurrent); err == nil {
				return openTaggedMP3(ctx, source, position-int64(stream.Buffered()), offset)
			}
		}
	}
	stream = bufio.NewReaderSize(stream, maxMP3Probe)
	var rate int
	var err error
	if tagged {
		offset, rate, err = mp3.ProbeAfterID3(mp3Probe{stream}, maxMP3Probe, offset)
	} else {
		rate, err = mp3.Probe(mp3Probe{stream}, maxMP3Probe, 0)
	}
	if err != nil || rate == 0 {
		return nil, probeError(ctx, err)
	}
	if _, err := stream.Discard(int(offset)); err != nil {
		return nil, err
	}
	return mp3.Open(ctx, stream)
}

type readSeekerAt interface {
	io.ReadSeeker
	io.ReaderAt
}

func openTaggedMP3(ctx context.Context, source readSeekerAt, start, offset int64) (*mp3.StreamDecoder, error) {
	if start < 0 || start > math.MaxInt64-offset {
		return nil, audio.ErrUnsupportedFormat
	}
	// ReadAt detects EOF without a size lookup or reading the tag payload.
	frameStart, rate, err := mp3.ProbeAfterID3(source, math.MaxInt64, start+offset)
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
	if offset >= int64(len(prefix)) {
		return 0, err
	}
	return copy(dst, prefix[offset:]), err
}

func probeError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return audio.ErrUnsupportedFormat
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
