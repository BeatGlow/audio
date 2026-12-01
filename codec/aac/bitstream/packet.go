package bitstream

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/config"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/heaac"
)

// PacketDecoder decodes AAC access units to planar PCM.
type PacketDecoder struct {
	decoder *heaac.Decoder
	err     error
}

// NewPacketDecoder initializes an AAC packet decoder.
func NewPacketDecoder(config *config.ASC, core *aaclc.Decoder) (*PacketDecoder, error) {
	var decoder *heaac.Decoder
	var err error
	if core == nil {
		decoder, err = heaac.NewDecoder(config)
	} else {
		decoder, err = heaac.NewDecoderWithCore(config, core)
	}
	if err != nil {
		return nil, FormatError(err)
	}
	return &PacketDecoder{decoder: decoder}, nil
}

// FormatError classifies unsupported AAC features as audio format errors.
func FormatError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, audio.ErrUnsupportedFormat) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}

func (d *PacketDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *PacketDecoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if d.err != nil {
		return nil, d.err
	}
	samples, err := d.decoder.Decode(packet)
	d.err = FormatError(err)
	return samples, d.err
}
