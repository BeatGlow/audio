package codec

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/tagdata"
)

// The cap covers the PCM from a single page at typical channel counts.
const maxOggPageSamples = 8 << 20

type oggVorbisDecoder struct {
	*vorbisPCM
	ctx       context.Context
	packets   *oggPackets
	tags      tagdata.Result
	position  int64
	haveStart bool
	closed    bool
	terminal  error
}

func openOggVorbis(ctx context.Context, source io.Reader) (*oggVorbisDecoder, error) {
	packets := &oggPackets{}
	headers, err := readOggVorbisHeaders(source, packets, 3)
	if err != nil {
		return nil, err
	}
	pcm, err := newVorbisPCM(headers)
	if err != nil {
		return nil, err
	}
	tags, _ := readVorbisCommentPacket(headers[1])
	return &oggVorbisDecoder{vorbisPCM: pcm, ctx: ctx, packets: packets, tags: tags}, nil
}

func readOggVorbisHeaders(source io.Reader, packets *oggPackets, count int) ([3][]byte, error) {
	var headers [3][]byte
	packets.source = &io.LimitedReader{R: source, N: oggMaxHeaderBytes}
	if _, err := packets.selectVorbis(); err != nil {
		return headers, err
	}
	for i := range count {
		packet, err := packets.next()
		if err != nil {
			return headers, oggRequired(err)
		}
		headers[i] = bytes.Clone(packet.data)
	}
	packets.source = source
	return headers, nil
}

func readOggVorbisTags(source io.Reader) (tagdata.Result, error) {
	headers, err := readOggVorbisHeaders(source, new(oggPackets), 2)
	if err != nil {
		return tagdata.Result{}, err
	}
	return readVorbisCommentPacket(headers[1])
}

func readVorbisCommentPacket(packet []byte) (tagdata.Result, error) {
	var tags tagdata.Result
	if len(packet) < 8 || string(packet[:7]) != "\x03vorbis" || packet[len(packet)-1]&1 == 0 {
		return tags, errors.New("invalid Vorbis comment header")
	}
	payload := packet[7 : len(packet)-1]
	err := tagdata.ReadVorbisComments(io.NewSectionReader(bytes.NewReader(payload), 0, int64(len(payload))), &tags)
	return tags, err
}

func (d *oggVorbisDecoder) MetadataTags() tagdata.Result { return d.tags }

func (d *oggVorbisDecoder) BufferedInput() int { return len(d.packets.page.body) - d.packets.offset }

func (d *oggVorbisDecoder) Close() error {
	d.closed = true
	return nil
}

func (d *oggVorbisDecoder) NextBlock() (any, error) {
	if d.closed {
		return nil, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return nil, d.terminal
	}
	for {
		d.samples = d.samples[:0]
		if err := d.decodePage(); err != nil {
			d.terminal = err
			return nil, err
		}
		if len(d.samples) != 0 {
			return d.planar(d.samples), nil
		}
	}
}

// Decode a page before publishing its PCM so its granule position can trim
// the start or end, including padding that spans multiple packets.
func (d *oggVorbisDecoder) decodePage() error {
	channels := len(d.format.Layout)
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		packet, err := d.packets.next()
		if err != nil {
			return err
		}
		d.samples, err = d.decoder.Decode(d.samples, packet.data)
		if err != nil {
			return err
		}
		if len(d.samples) > maxOggPageSamples {
			return errors.New("decoded samples exceed the Ogg page limit")
		}
		if !packet.pageEnd {
			continue
		}
		frames := int64(len(d.samples) / channels)
		if packet.granule < 0 {
			return errors.New("invalid Vorbis audio page granule")
		}
		if packet.streamEnd {
			keep := packet.granule - d.position
			if keep < 0 || keep > frames {
				return errors.New("invalid final Vorbis granule")
			}
			d.samples = d.samples[:int(keep)*channels]
			d.terminal = io.EOF
			if keep == 0 {
				return io.EOF
			}
		} else if !d.haveStart && packet.granule < frames {
			d.samples = d.samples[int(frames-packet.granule)*channels:]
		}
		d.haveStart = true
		d.position = packet.granule
		return d.ctx.Err()
	}
}
