package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/opus"
)

// Give decoder history 160 ms to settle after a jump. RFC 7845 recommends
// at least 80 ms of pre-roll at 48 kHz.
const opusSeekPreRoll = 7680

type mp4OpusDecoder struct {
	ctx       context.Context
	media     *m4a.Reader
	input     *mp4Input
	decoder   *opus.Decoder
	head      []byte
	start     int64
	block     []byte
	skip      int64
	remaining int64
	count     int64
	terminal  error
}

func openMP4Opus(ctx context.Context, source *io.SectionReader) (*mp4OpusDecoder, error) {
	input := &mp4Input{SectionReader: source, remaining: maxMP4Metadata}
	media, err := m4a.NewReader(input, m4a.WithOpus(), m4a.WithMaxBoxBuffer(maxMP4Metadata), m4a.WithMaxSamples(maxPackets))
	if errors.Is(err, m4a.ErrSampleLimit) {
		return nil, fmt.Errorf("%w: %w", errPacketLimit, err)
	}
	if errors.Is(err, m4a.ErrUnsupported) {
		return nil, fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	if err != nil {
		return nil, err
	}
	info := media.Info()
	decoder, err := opus.NewDecoder(info.OpusHead)
	if err != nil {
		return nil, opusFormatError(err)
	}
	// When present, the edit list is authoritative.
	start, count, err := media.PresentationFrames()
	if err != nil {
		if errors.Is(err, m4a.ErrUnsupported) {
			err = fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
		}
		return nil, err
	}
	if !info.HasEditList {
		// Some fragmented muxers omit the edit list and still write dOps pre-skip.
		start = min(decoder.PreSkip(), count)
		count -= start
	}
	return &mp4OpusDecoder{
		ctx: ctx, input: input, media: media, decoder: decoder,
		head: info.OpusHead, start: start, block: make([]byte, 4096),
		skip: start, remaining: count, count: count,
	}, nil
}

func (d *mp4OpusDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *mp4OpusDecoder) FrameCount() (int64, bool) { return d.count, true }

func (d *mp4OpusDecoder) SeekFrame(frame int64) error {
	if d.terminal == io.ErrClosedPipe {
		return d.terminal
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 || frame > d.count {
		return m4a.ErrOutOfRange
	}
	if frame == d.count {
		d.remaining, d.terminal = 0, io.EOF
		return nil
	}
	decoder, err := opus.NewDecoder(d.head)
	if err != nil {
		return err
	}
	target := d.start + frame
	anchor, err := d.media.SeekMediaFrame(max(0, target-opusSeekPreRoll))
	if err != nil {
		return err
	}
	d.decoder, d.terminal = decoder, nil
	d.skip, d.remaining = target-anchor, d.count-frame
	return nil
}

func (d *mp4OpusDecoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func (d *mp4OpusDecoder) NextBlock() (audio.Buffer[float32], error) {
	if d.terminal != nil {
		return nil, d.terminal
	}
	for d.remaining > 0 {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		d.input.remaining = maxMP4PacketRead
		size, err := d.media.ReadFrameInto(d.block)
		if errors.Is(err, io.ErrShortBuffer) && size <= maxMP4PacketRead {
			d.block = slices.Grow(d.block[:0], size)[:size]
			size, err = d.media.ReadFrameInto(d.block)
		}
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			d.terminal = err
			return nil, d.terminal
		}
		block, err := d.decoder.Decode(d.block[:size])
		if err != nil {
			d.terminal = err
			return nil, err
		}
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		frames := int64(block.Frames())
		start := min(d.skip, frames)
		d.skip -= start
		keep := min(d.remaining, frames-start)
		if keep > 0 {
			d.remaining -= keep
			trimPacketPlanes(block, start, start+keep)
			return block, nil
		}
	}
	return nil, io.EOF
}

func opusFormatError(err error) error {
	if errors.Is(err, opus.ErrUnsupported) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}
