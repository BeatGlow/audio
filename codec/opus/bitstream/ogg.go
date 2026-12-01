// Package bitstream handles OPUS container mappings.
package bitstream

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/opus"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Identifier identifies OPUS audio.
const Identifier = "Opus"

// OggDecoder reads decoded audio from a selected Ogg logical stream.
type OggDecoder struct {
	ctx      context.Context
	packets  *ogg.Reader
	tags     tagdata.Result
	terminal error
	decoder  *opus.Decoder
	head     []byte
	origin   int64
	pcm      audio.Buffer[float32]
	skip     int64
	granule  int64
	started  bool
}

// OpenOgg consumes the identification and metadata packets of a selected stream.
func OpenOgg(ctx context.Context, packets *ogg.Reader) (*OggDecoder, error) {
	head, err := packets.NextHeader()
	if err != nil {
		return nil, err
	}
	decoder, err := opus.NewDecoder(head)
	if err != nil {
		return nil, opus.FormatError(err)
	}
	head = bytes.Clone(head)
	payload, err := readOpusCommentPacket(packets)
	if err != nil {
		return nil, err
	}
	tags, _ := readOggComments(payload)
	return &OggDecoder{
		ctx: ctx, packets: packets, tags: tags,
		decoder: decoder, pcm: make(audio.Buffer[float32], len(decoder.PCMFormat().Layout)),
		head: head, skip: decoder.PreSkip(),
	}, nil
}

// ReadOggTags reads metadata packets from a selected stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	if _, err := packets.NextHeader(); err != nil {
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

func (d *OggDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *OggDecoder) NextBlock() (audio.Buffer[float32], error) {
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

func (d *OggDecoder) decodePage() error {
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
		if frames*int64(len(d.pcm)) > ogg.MaxDecodedPageSamples {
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

func (d *OggDecoder) trimPage(packet ogg.Packet, frames int64) error {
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
	for ch := range d.pcm {
		d.pcm[ch] = d.pcm[ch][start:keep:keep]
	}
	return d.ctx.Err()
}

// MetadataTags returns the tags from the Ogg headers.
func (d *OggDecoder) MetadataTags() tagdata.Result { return d.tags }

// BufferedInput reports bytes remaining in the current Ogg page.
func (d *OggDecoder) BufferedInput() int { return d.packets.Buffered() }

// Close releases playback state. The caller owns the source.
func (d *OggDecoder) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func oggRequired(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// InspectOgg reports the sample rate from a compatible identification packet.
func InspectOgg(packet []byte) int {
	if len(packet) >= 19 && string(packet[:8]) == "OpusHead" && packet[8]&0xf0 == 0 && packet[9] != 0 {
		return 48000
	}
	return 0
}

func readOggComments(payload []byte) (tagdata.Result, error) {
	var tags tagdata.Result
	err := tagdata.ReadVorbisCommentBytes(payload, &tags)
	return tags, err
}
