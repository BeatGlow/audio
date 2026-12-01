package bitstream

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OggDecoder decodes a selected Vorbis logical stream.
type OggDecoder struct {
	ctx      context.Context
	packets  *ogg.Reader
	tags     tagdata.Result
	terminal error
	*PacketDecoder
	position  int64
	haveStart bool
}

// OpenOgg reads the headers of a selected Vorbis stream.
func OpenOgg(ctx context.Context, packets *ogg.Reader) (*OggDecoder, error) {
	headers, err := readOggVorbisHeaders(packets, 3)
	if err != nil {
		return nil, err
	}
	pcm, err := newPacketDecoder(headers)
	if err != nil {
		return nil, err
	}
	tags, _ := readVorbisCommentPacket(headers[1])
	return &OggDecoder{
		ctx: ctx, packets: packets, tags: tags,
		PacketDecoder: pcm,
	}, nil
}

func readOggVorbisHeaders(packets *ogg.Reader, count int) ([3][]byte, error) {
	var headers [3][]byte
	for i := range count {
		packet, err := packets.NextHeader()
		if err != nil {
			return headers, err
		}
		headers[i] = bytes.Clone(packet)
	}
	return headers, nil
}

// ReadOggTags reads metadata headers of a selected Vorbis stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	headers, err := readOggVorbisHeaders(packets, 2)
	if err != nil {
		return tagdata.Result{}, err
	}
	return readVorbisCommentPacket(headers[1])
}

func readVorbisCommentPacket(packet []byte) (tagdata.Result, error) {
	if len(packet) < 8 || string(packet[:7]) != "\x03vorbis" || packet[len(packet)-1]&1 == 0 {
		return tagdata.Result{}, errors.New("invalid Vorbis comment header")
	}
	var tags tagdata.Result
	err := tagdata.ReadVorbisCommentBytes(packet[7:len(packet)-1], &tags)
	return tags, err
}

func (d *OggDecoder) NextBlock() (audio.Buffer[int32], error) {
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
func (d *OggDecoder) decodePage() error {
	channels := len(d.format.Layout)
	for {
		if err := d.ctx.Err(); err != nil {
			return err
		}
		packet, err := d.packets.Next()
		if err != nil {
			return err
		}
		d.samples, err = d.decoder.Decode(d.samples, packet.Data)
		if err != nil {
			return err
		}
		if len(d.samples) > ogg.MaxDecodedPageSamples {
			return errors.New("decoded samples exceed the Ogg page limit")
		}
		if !packet.PageEnd {
			continue
		}
		frames := int64(len(d.samples) / channels)
		if packet.Granule < 0 {
			return errors.New("invalid Vorbis audio page granule")
		}
		if packet.StreamEnd {
			keep := packet.Granule - d.position
			if keep < 0 || keep > frames {
				return errors.New("invalid final Vorbis granule")
			}
			d.samples = d.samples[:int(keep)*channels]
			d.terminal = io.EOF
			if keep == 0 {
				return io.EOF
			}
		} else if !d.haveStart && packet.Granule < frames {
			d.samples = d.samples[int(frames-packet.Granule)*channels:]
		}
		d.haveStart = true
		d.position = packet.Granule
		return d.ctx.Err()
	}
}

// MetadataTags returns the tags from the Vorbis headers.
func (d *OggDecoder) MetadataTags() tagdata.Result { return d.tags }

// BufferedInput reports bytes remaining in the current Ogg page.
func (d *OggDecoder) BufferedInput() int { return d.packets.Buffered() }

// Close releases playback state. The caller owns the source.
func (d *OggDecoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}
