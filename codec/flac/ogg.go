package flac

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"

	"github.com/mewkiz/flac/meta"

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
	packet bytes.Buffer
}

func newOggOutput(w io.Writer) *oggOutput {
	return &oggOutput{writer: codec.NewOggWriter(w)}
}

func (o *oggOutput) writeHeaders(blocks []*meta.Block) error {
	const streamHeaderSize = streamInfoOffset + streamInfoSize
	head := []byte("\x7fFLAC\x01\x00")
	head = binary.BigEndian.AppendUint16(head, uint16(len(blocks)))
	head = append(head, o.packet.Next(streamHeaderSize)...)
	if err := o.writer.WritePacket(head, 0); err != nil {
		return err
	}
	const blockHeaderSize = 4
	for _, block := range blocks {
		packet := o.packet.Next(blockHeaderSize + int(block.Length))
		if err := o.writer.WritePacket(packet, 0); err != nil {
			return err
		}
	}
	o.packet = bytes.Buffer{} // Release artwork and header staging.
	return o.writer.Flush()
}

func (o *oggOutput) writeFrame(samples uint64) error {
	err := o.writer.WritePacket(o.packet.Bytes(), int64(samples))
	o.packet.Reset()
	return err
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
