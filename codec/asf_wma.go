package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/internal/wma"
)

const wmaASFFormat = "ASF/WMA"

type asfWMADecoder struct {
	*wma.Decoder
	ctx      context.Context
	packets  *asfPackets
	tags     tagdata.Result
	pcm      audio.Buffer[float32]
	terminal error
}

func openASFWMA(ctx context.Context, source *io.SectionReader) (*asfWMADecoder, error) {
	info, err := readASFHeader(source, source.Size(), true)
	if err != nil {
		return nil, err
	}
	packets, err := openASFPackets(source, source.Size(), info)
	if err != nil {
		return nil, err
	}
	decoder, err := wma.Open(info.config)
	if err != nil {
		return nil, err
	}
	return &asfWMADecoder{
		Decoder: decoder, ctx: ctx, packets: packets, tags: info.tags,
		pcm: make(audio.Buffer[float32], len(decoder.PCMFormat().Layout)),
	}, nil
}

func (d *asfWMADecoder) MetadataTags() tagdata.Result { return d.tags }

func (d *asfWMADecoder) Close() error {
	d.Decoder = nil
	d.packets = nil
	d.pcm = nil
	return nil
}

func (d *asfWMADecoder) NextBlock() (audio.Buffer[float32], error) {
	if d.Decoder == nil {
		return nil, io.ErrClosedPipe
	}
	for i := range d.pcm {
		d.pcm[i] = d.pcm[i][:0]
	}
	for d.terminal == nil {
		data, err := d.packets.next(d.ctx)
		switch err {
		case io.EOF:
			d.terminal = io.EOF
			if err := d.Drain(d.appendPCM); err != nil {
				d.terminal = err
			}
		case nil:
			d.terminal = d.Decode(data, d.appendPCM)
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

func (d *asfWMADecoder) appendPCM(block audio.Buffer[float32]) error {
	for i, plane := range block {
		d.pcm[i] = append(d.pcm[i], plane...)
	}
	return d.ctx.Err()
}
