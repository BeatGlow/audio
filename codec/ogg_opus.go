package codec

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/opus"
	"github.com/BeatGlow/audio/internal/tagdata"
)

type oggOpusDecoder struct {
	oggAudioState
	decoder *opus.Decoder
	head    []byte
	origin  int64
	pcm     audio.Buffer[float32]
	skip    int64
	granule int64
	started bool
}

func openOggOpus(ctx context.Context, packets *ogg.Reader) (*oggOpusDecoder, error) {
	head, err := readOggHeaderPacket(packets)
	if err != nil {
		return nil, err
	}
	decoder, err := opus.NewDecoder(head)
	if err != nil {
		return nil, opusFormatError(err)
	}
	head = bytes.Clone(head)
	payload, err := readOpusCommentPacket(packets)
	if err != nil {
		return nil, err
	}
	tags, _ := readOggComments(payload)
	return &oggOpusDecoder{
		oggAudioState: oggAudioState{ctx: ctx, packets: packets, tags: tags},
		decoder:       decoder, pcm: make(audio.Buffer[float32], len(decoder.PCMFormat().Layout)),
		head: head, skip: decoder.PreSkip(),
	}, nil
}

func readOggOpusTags(packets *ogg.Reader) (tagdata.Result, error) {
	if _, err := readOggHeaderPacket(packets); err != nil {
		return tagdata.Result{}, err
	}
	payload, err := readOpusCommentPacket(packets)
	if err != nil {
		return tagdata.Result{}, err
	}
	return readOggComments(payload)
}

func readOpusCommentPacket(packets *ogg.Reader) ([]byte, error) {
	packet, err := packets.Next()
	if err != nil {
		return nil, oggRequired(err)
	}
	if len(packet.Data) < 8 || string(packet.Data[:8]) != "OpusTags" || !packet.PageEnd || packet.Granule != 0 || !packets.EndOfPage() {
		return nil, errors.New("invalid OpusTags header")
	}
	return packet.Data[8:], nil
}

func (d *oggOpusDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *oggOpusDecoder) NextBlock() (audio.Buffer[float32], error) {
	for d.terminal == nil {
		for ch := range d.pcm {
			d.pcm[ch] = d.pcm[ch][:0]
		}
		if err := d.decodePage(); err != nil {
			d.terminal = err
			break
		}
		if d.pcm.Frames() != 0 {
			return d.pcm, nil
		}
	}
	return nil, d.terminal
}

func (d *oggOpusDecoder) decodePage() error {
	var frames int64
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		packet, err := d.packets.Next()
		if err != nil {
			return err
		}
		block, err := d.decoder.Decode(packet.Data)
		if err != nil {
			return err
		}
		frames += int64(block.Frames())
		if frames*int64(len(d.pcm)) > maxOggPageSamples {
			return errors.New("decoded samples exceed the Ogg page limit")
		}
		for ch, plane := range block {
			d.pcm[ch] = append(d.pcm[ch], plane...)
		}
		if packet.PageEnd {
			return d.trimPage(packet, frames)
		}
	}
}

func (d *oggOpusDecoder) trimPage(packet ogg.Packet, frames int64) error {
	if packet.Granule < 0 || packet.Granule < d.granule {
		return errors.New("invalid Opus audio page granule")
	}
	if !d.started {
		// An initial positive origin can occur in cropped and live streams.
		d.origin = max(0, packet.Granule-frames)
		d.granule = d.origin
		d.started = true
	}
	keep := packet.Granule - d.granule
	if !packet.StreamEnd && keep != frames || keep > frames || packet.StreamEnd && keep < d.skip {
		return errors.New("decoded duration disagrees with Opus granule")
	}
	start := min(d.skip, keep)
	d.skip -= start
	d.granule = packet.Granule
	if packet.StreamEnd {
		d.terminal = io.EOF
	}
	trimPacketPlanes(d.pcm, start, keep)
	return d.ctx.Err()
}
