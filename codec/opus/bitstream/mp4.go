package bitstream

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

// MP4Decoder decodes an Opus track from MP4.
type MP4Decoder struct {
	ctx       context.Context
	media     *m4a.Reader
	input     *m4a.BoundedInput
	decoder   *opus.Decoder
	head      []byte
	start     int64
	block     []byte
	skip      int64
	remaining int64
	count     int64
	terminal  error
}

// OpenMP4 opens the Opus track in a seekable MP4 source.
func OpenMP4(ctx context.Context, source *io.SectionReader) (*MP4Decoder, error) {
	input := &m4a.BoundedInput{SectionReader: source, Remaining: m4a.MetadataReadLimit}
	media, err := m4a.NewReader(input, m4a.WithOpus(), m4a.WithMaxBoxBuffer(m4a.MetadataReadLimit), m4a.WithMaxSamples(m4a.SampleLimit))
	if errors.Is(err, m4a.ErrSampleLimit) {
		return nil, fmt.Errorf("audio exceeds the compressed packet limit: %w", err)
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
		return nil, opus.FormatError(err)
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
	return &MP4Decoder{
		ctx: ctx, input: input, media: media, decoder: decoder,
		head: info.OpusHead, start: start, block: make([]byte, 4096),
		skip: start, remaining: count, count: count,
	}, nil
}

func (d *MP4Decoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *MP4Decoder) FrameCount() (int64, bool) { return d.count, true }

func (d *MP4Decoder) SeekFrame(frame int64) error {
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
	anchor, err := d.media.SeekMediaFrame(max(0, target-opus.SeekPreRoll))
	if err != nil {
		return err
	}
	d.decoder, d.terminal = decoder, nil
	d.skip, d.remaining = target-anchor, d.count-frame
	return nil
}

func (d *MP4Decoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func (d *MP4Decoder) NextBlock() (audio.Buffer[float32], error) {
	if d.terminal != nil {
		return nil, d.terminal
	}
	for d.remaining > 0 {
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		d.input.Remaining = m4a.PacketReadLimit
		size, err := d.media.ReadFrameInto(d.block)
		if errors.Is(err, io.ErrShortBuffer) && size <= m4a.PacketReadLimit {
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
			for ch := range block {
				end := start + keep
				block[ch] = block[ch][start:end:end]
			}
			return block, nil
		}
	}
	return nil, io.EOF
}
