package aac

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// packetDecoder decodes AAC access units to planar PCM.
type packetDecoder struct {
	decoder *heaac.Decoder
	err     error
}

// newPacketDecoder initializes an AAC packet decoder.
func newPacketDecoder(config *mpeg4audio.ASC, core *aaclc.Decoder) (*packetDecoder, error) {
	var decoder *heaac.Decoder
	var err error
	if core == nil {
		decoder, err = heaac.NewDecoder(config)
	} else {
		decoder, err = heaac.NewDecoderWithCore(config, core)
	}
	if err != nil {
		return nil, formatError(err)
	}
	return &packetDecoder{decoder: decoder}, nil
}

// formatError classifies unsupported AAC features as audio format errors.
func formatError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, media.ErrUnsupported) {
		return fmt.Errorf("%w: %w", media.ErrUnsupported, err)
	}
	return err
}

func (d *packetDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *packetDecoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if d.err != nil {
		return nil, d.err
	}
	samples, err := d.decoder.Decode(packet)
	d.err = formatError(err)
	return samples, d.err
}

// lcDecoder decodes AAC-LC packets and checks for unsupported embedded SBR.
type lcDecoder struct {
	*aaclc.Decoder
}

func (d *lcDecoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	block, err := d.Decoder.Decode(packet)
	for _, extension := range d.Extensions() {
		switch extension.Data[0] >> 4 {
		case 13, 14:
			return nil, fmt.Errorf("%w: %w: embedded SBR in AAC-LC", media.ErrUnsupported, errors.ErrUnsupported)
		}
	}
	return block, err
}
