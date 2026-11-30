package codec

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/internal/wma"
)

const wmaASFFormat = "ASF/WMA"

type wmaPacketDecoder[T audio.Sample] interface {
	PCMFormat() audio.Format
	Decode([]byte, func(audio.Buffer[T]) error) error
	Drain(func(audio.Buffer[T]) error) error
}

type asfWMADecoder[T audio.Sample] struct {
	decoder  wmaPacketDecoder[T]
	ctx      context.Context
	packets  *asfPackets
	source   *io.SectionReader
	info     asfInfo
	open     func([]byte) (wmaPacketDecoder[T], error)
	pcm      audio.Buffer[T]
	pending  audio.Buffer[T]
	coded    []byte
	terminal error
}

func openASFWMA(ctx context.Context, source *io.SectionReader) (nativeBlockDecoder, error) {
	info, err := readASFHeader(source, source.Size(), true)
	if err != nil {
		return nil, err
	}
	if info.stream == 0 {
		return nil, audio.ErrUnsupportedFormat
	}
	switch binary.LittleEndian.Uint16(info.config) {
	case 0x000a:
		return openTypedWMA[float32](ctx, source, info, wma.OpenVoice)
	case 0x0162:
		return openTypedWMA[float32](ctx, source, info, wma.OpenPro)
	case 0x0163:
		return openTypedWMA[int32](ctx, source, info, wma.OpenLossless)
	}
	return openTypedWMA[float32](ctx, source, info, wma.Open)
}

func openTypedWMA[T audio.Sample, D wmaPacketDecoder[T]](
	ctx context.Context,
	source *io.SectionReader,
	info asfInfo,
	open func([]byte) (D, error),
) (*asfWMADecoder[T], error) {
	d := &asfWMADecoder[T]{
		ctx:    ctx,
		source: source,
		info:   info,
		open: func(config []byte) (wmaPacketDecoder[T], error) {
			decoder, err := open(config)
			if err != nil {
				return nil, err
			}
			return decoder, nil
		},
	}
	return d.restart()
}

func (d *asfWMADecoder[T]) restart() (*asfWMADecoder[T], error) {
	packets, err := openASFPackets(d.source, d.source.Size(), d.info)
	if err != nil {
		return nil, err
	}
	decoder, err := d.open(d.info.config)
	if err != nil {
		return nil, err
	}
	next := *d
	next.decoder, next.packets = decoder, packets
	next.pcm = make(audio.Buffer[T], len(decoder.PCMFormat().Layout))
	next.pending, next.terminal, next.coded = nil, nil, nil
	return &next, nil
}

func (d *asfWMADecoder[T]) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *asfWMADecoder[T]) MetadataTags() tagdata.Result { return d.info.tags }

func (d *asfWMADecoder[T]) Close() error {
	d.decoder, d.packets, d.source = nil, nil, nil
	d.pcm, d.pending, d.coded = nil, nil, nil
	return nil
}

// SeekFrame reconstructs codec history by playing from the beginning. ASF's
// millisecond offsets cannot determine an exact WMA frame after a restart.
func (d *asfWMADecoder[T]) SeekFrame(frame int64) error {
	if d.decoder == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if frame < 0 {
		return fmt.Errorf("invalid WMA seek frame %d", frame)
	}
	next, err := d.restart()
	if err != nil {
		return err
	}
	for skip := frame; skip != 0; {
		block, err := next.NextBlock()
		if err == io.EOF {
			return fmt.Errorf("WMA seek frame %d is beyond the end", frame)
		}
		if err != nil {
			return err
		}
		frames := int64(block.Frames())
		if skip < frames {
			trimPacketPlanes(block, skip, frames)
			next.pending = block
			break
		}
		skip -= frames
	}
	*d = *next
	return nil
}

func (d *asfWMADecoder[T]) NextBlock() (audio.Buffer[T], error) {
	if d.decoder == nil {
		return nil, io.ErrClosedPipe
	}
	if d.pending != nil {
		block := d.pending
		d.pending = nil
		return block, nil
	}
	for i := range d.pcm {
		d.pcm[i] = d.pcm[i][:0]
	}
	for d.terminal == nil {
		data, err := d.nextCodecBlock()
		switch err {
		case io.EOF:
			d.terminal = io.EOF
			if err := d.decoder.Drain(d.appendPCM); err != nil {
				d.terminal = err
			}
		case nil:
			d.terminal = d.decoder.Decode(data, d.appendPCM)
		default:
			d.terminal = err
		}
		if err := d.ctx.Err(); err != nil {
			return nil, err
		}
		if d.pcm.Frames() > 0 {
			return d.pcm, nil
		}
	}
	return nil, d.terminal
}

// ASF audio media objects can carry multiple WAVEFORMATEX blocks (ASF 9.1.2).
// Consume them before advancing the packet reader, which owns their storage.
func (d *asfWMADecoder[T]) nextCodecBlock() ([]byte, error) {
	align := int(d.packets.blockAlign)
	if len(d.coded) == 0 {
		object, err := d.packets.next(d.ctx)
		if err != nil {
			return nil, err
		}
		if align == 0 || len(object) == 0 || len(object)%align != 0 {
			return nil, fmt.Errorf("ASF audio object of %d bytes is not aligned to %d", len(object), align)
		}
		d.coded = object
	}
	block := d.coded[:align]
	d.coded = d.coded[align:]
	return block, nil
}

func (d *asfWMADecoder[T]) appendPCM(block audio.Buffer[T]) error {
	const maxPCMPacketFrames = 1 << 18
	if block.Frames() > maxPCMPacketFrames-d.pcm.Frames() {
		return fmt.Errorf("WMA packet exceeds the decoded frame limit")
	}
	for i, plane := range block {
		d.pcm[i] = append(d.pcm[i], plane...)
	}
	return d.ctx.Err()
}
