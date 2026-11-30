package flac

import (
	"context"
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

// Ogg encodes FLAC in an Ogg stream. It accepts the same PCM and metadata as
// Native, with smaller metadata limits for Ogg packets.
type Ogg struct{}

var _ audio.EncoderSpec = Ogg{}

// OpenEncoder implements audio.EncoderSpec.
func (Ogg) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openEncoder(ctx, w, config, containerOgg)
}

type oggOutput struct {
	writer *codec.OggWriter
}

func newOggOutput(w io.Writer) *oggOutput {
	return &oggOutput{writer: codec.NewOggWriter(w)}
}

func (o *oggOutput) writeHeaders(stream []byte, blocks []metadataBlock) error {
	// The mapping 1.0 identification packet embeds the FLAC signature and
	// STREAMINFO. Every subsequent metadata block is its own header packet.
	var head [9 + streamInfoOffset + streamInfoSize]byte
	copy(head[:7], "\x7fFLAC\x01\x00")
	binary.BigEndian.PutUint16(head[7:9], uint16(len(blocks)))
	copy(head[9:], stream)
	if err := o.writer.WriteHeaderPacket(head[:]); err != nil {
		return err
	}
	for _, block := range blocks {
		if err := o.writer.WriteHeaderPacket(block); err != nil {
			return err
		}
	}
	return o.writer.Flush()
}

func (o *oggOutput) writeFrame(data []byte, samples uint64) error {
	return o.writer.WritePacket(data, int64(samples))
}

func (o *oggOutput) finish(samples uint64) error {
	if samples == 0 {
		// Use the empty EOS packet accepted by Ogg FLAC decoders.
		if err := o.writer.WritePacket(nil, 0); err != nil {
			return err
		}
	}
	return o.writer.Finish()
}
