package wma

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/wma"
	"github.com/BeatGlow/audio/media"
)

// ID is the codec ID.
const ID media.CodecID = "wma"

// Codec decodes Windows Media Audio.
type Codec struct{}

var _ media.DecodeCodec = Codec{}

func init() { media.RegisterCodec(Codec{}) }

// ID implements media.Codec.
func (Codec) ID() media.CodecID { return ID }

func classify(err error) error {
	err = fmt.Errorf("media: wma: %w", err)
	if errors.Is(err, media.ErrUnsupported) {
		return media.Unsupportedf("%w", err)
	}
	return err
}

// NewDecoder implements media.DecodeCodec.
func (Codec) NewDecoder(ctx context.Context, s media.Stream) (media.PacketDecoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.Config) < 2 {
		return nil, classify(io.ErrUnexpectedEOF)
	}
	config := append([]byte(nil), s.Config...)
	var d media.PacketDecoder
	var err error
	switch binary.LittleEndian.Uint16(config) {
	case 0x000a:
		d, err = newDecoder[float32](ctx, config, wma.OpenVoice)
	case 0x0162:
		d, err = newDecoder[float32](ctx, config, wma.OpenPro)
	case 0x0163:
		d, err = newDecoder[int32](ctx, config, wma.OpenLossless)
	default:
		d, err = newDecoder[float32](ctx, config, wma.Open)
	}
	if err != nil {
		return nil, classify(err)
	}
	return d, nil
}

type decoder[T audio.Sample] struct {
	ctx     context.Context
	config  []byte
	open    func([]byte) (wma.PacketDecoder[T], error)
	dec     wma.PacketDecoder[T]
	format  audio.Format
	pcm     audio.Buffer[T]
	preRoll int64
	dirty   bool  // The decoder has taken a block since it was opened.
	failed  error // A failure that came after some output, reported on the next call.
}

var _ media.PreRoller = (*decoder[float32])(nil)

func newDecoder[T audio.Sample, D wma.PacketDecoder[T]](ctx context.Context, config []byte, open func([]byte) (D, error)) (media.PacketDecoder, error) {
	d := &decoder[T]{
		ctx:    ctx,
		config: config,
		open: func(config []byte) (wma.PacketDecoder[T], error) {
			dec, err := open(config)
			if err != nil {
				return nil, err
			}
			return dec, nil
		},
		preRoll: math.MaxInt64,
	}
	if wma.ColdStart(config) {
		d.preRoll = 0
	}
	if err := d.start(); err != nil {
		return nil, err
	}
	d.format = d.dec.PCMFormat()
	return d, nil
}

func (d *decoder[T]) start() error {
	dec, err := d.open(d.config)
	if err != nil {
		return err
	}
	d.dec, d.dirty, d.failed = dec, false, nil
	d.pcm = make(audio.Buffer[T], len(dec.PCMFormat().Layout))
	return nil
}

func (d *decoder[T]) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller.
func (d *decoder[T]) PreRoll() int64 { return d.preRoll }

// Reset starts the decoder over, for the first packet of a seek.
func (d *decoder[T]) Reset() error {
	if !d.dirty {
		return nil
	}
	return d.start()
}

func (d *decoder[T]) Close() error {
	d.dec = nil
	return nil
}

func (d *decoder[T]) appendPCM(block audio.Buffer[T]) error {
	const maxPCMPacketFrames = 1 << 18
	if block.Frames() > maxPCMPacketFrames-d.pcm.Frames() {
		return fmt.Errorf("media: wma: packet exceeds the decoded frame limit")
	}
	for i, plane := range block {
		d.pcm[i] = append(d.pcm[i], plane...)
	}
	return d.ctx.Err()
}

func (d *decoder[T]) clear() {
	for i := range d.pcm {
		d.pcm[i] = d.pcm[i][:0]
	}
}

func (d *decoder[T]) Decode(p media.Packet, emit func(audio.Block) error) error {
	if d.dec == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.failed != nil {
		return d.failed
	}
	d.clear()
	d.dirty = true
	if err := d.dec.Decode(p.Data, d.appendPCM); err != nil {
		return d.fail(err, emit)
	}
	return d.emit(emit)
}

func (d *decoder[T]) Flush(emit func(audio.Block) error) error {
	if d.dec == nil {
		return io.ErrClosedPipe
	}
	if d.failed != nil {
		return d.failed
	}
	d.clear()
	d.dirty = true
	if err := d.dec.Drain(d.appendPCM); err != nil {
		// No call follows a Flush to carry the failure, so it goes now and
		// the frames decoded before it are dropped.
		return d.fail(err, nil)
	}
	return d.emit(emit)
}

func (d *decoder[T]) emit(emit func(audio.Block) error) error {
	if d.pcm.Frames() == 0 {
		return nil
	}
	return emit(d.pcm)
}

// fail ends the stream with err. A packet can decode some frames before it
// fails; those are emitted first, and the failure comes with the next call.
// With no emit function the failure returns at once.
// A decoder's end of input must not read as the end of the stream.
func (d *decoder[T]) fail(err error, emit func(audio.Block) error) error {
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	if emit == nil || d.pcm.Frames() == 0 || d.ctx.Err() != nil {
		return err
	}
	d.failed = err
	return d.emit(emit)
}
