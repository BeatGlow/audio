package ape

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"

	apecore "github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "ape"

// Codec decodes Monkey's Audio.
type Codec struct{}

var _ media.DecodeCodec = Codec{}

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

// parseConfig parses Stream.Config. It returns the header fields the decoder
// uses; the fields that locate data in the file are not meaningful.
func parseConfig(config []byte) (apecore.Header, error) {
	h, err := apecore.Read(bytes.NewReader(config), math.MaxInt64)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return apecore.Header{}, err
	}
	if int64(len(config)) != h.ConfigSize() {
		return apecore.Header{}, fmt.Errorf("%w: the configuration holds %d bytes, want %d",
			io.ErrUnexpectedEOF, len(config), h.ConfigSize())
	}
	return h, nil
}

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h, err := parseConfig(s.Config)
	if err != nil {
		return nil, classify(err)
	}
	kind := audio.SignedPCM
	if h.FloatingPoint() {
		kind = audio.FloatPCM
	}
	layout := audio.LayoutFromMask(h.Channels, 0)
	if len(s.Format.Layout) != 0 {
		if len(s.Format.Layout) != h.Channels {
			return nil, fmt.Errorf("media: ape: %w: the layout has %d channels, the stream %d",
				audio.ErrFormat, len(s.Format.Layout), h.Channels)
		}
		layout = slices.Clone(s.Format.Layout)
	}
	return &decoder{
		ctx: ctx,
		h:   h,
		fd:  apecore.NewFrameDecoder(ctx, h),
		format: audio.Format{
			RateHz:   h.Rate,
			Layout:   layout,
			Encoding: audio.Encoding{Kind: kind, Bits: h.Depth},
		},
	}, nil
}

func classify(err error) error {
	err = fmt.Errorf("media: ape: %w", err)
	if errors.Is(err, apecore.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

type decoder struct {
	ctx    context.Context
	h      apecore.Header
	fd     *apecore.FrameDecoder
	format audio.Format
}

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// Reset does nothing: frames carry no state.
func (d *decoder) Reset() error { return nil }

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if len(p.Data) < 1+4 || (len(p.Data)-1)%4 != 0 || p.Duration < 1 || p.Duration > d.h.FrameBlocks {
		return fmt.Errorf("media: ape: %w: invalid packet", audio.ErrFormat)
	}
	block, err := d.fd.Decode(p.Data[1:], int(p.Data[0]), int(p.Duration))
	if err != nil {
		return fmt.Errorf("media: ape: frame at %d: %w", p.PTS, err)
	}
	return emit(block)
}
