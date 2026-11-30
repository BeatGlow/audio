package codec

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/heaac"
)

type aacPacketDecoder struct {
	decoder *heaac.Decoder
	err     error
}

func newAACPacketDecoder(config *heaac.ASC) (*aacPacketDecoder, error) {
	decoder, err := heaac.NewDecoder(config)
	if err != nil {
		return nil, aacFormatError(err)
	}
	return &aacPacketDecoder{decoder: decoder}, nil
}

func aacFormatError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, audio.ErrUnsupportedFormat) {
		return fmt.Errorf("%w: %w", audio.ErrUnsupportedFormat, err)
	}
	return err
}

func (d *aacPacketDecoder) PCMFormat() audio.Format { return d.decoder.PCMFormat() }

func (d *aacPacketDecoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if d.err != nil {
		return nil, d.err
	}
	samples, err := d.decoder.Decode(packet)
	d.err = aacFormatError(err)
	return samples, d.err
}
