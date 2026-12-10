// Package alac encodes and decodes Apple Lossless.
package alac

import (
	"fmt"

	"github.com/BeatGlow/audio"
)

// PacketDecoder decodes ALAC packets one at a time, without a container.
type PacketDecoder struct {
	d     *packetDecoder
	block [maxChannels][]int32
}

// NewPacketDecoder opens a decoder for the configuration of an
// ALACSpecificConfig.
func NewPacketDecoder(config PacketConfig) (*PacketDecoder, error) {
	d, err := newPacketDecoder(config)
	if err != nil {
		return nil, err
	}
	return &PacketDecoder{d: d}, nil
}

// PCMFormat reports the native sample rate, ordered channels and depth.
func (p *PacketDecoder) PCMFormat() audio.Format {
	channels := int(p.d.config.NumChannels)
	return audio.Format{
		RateHz:   int(p.d.config.SampleRate),
		Layout:   PCMLayout(channels),
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: int(p.d.config.BitDepth)},
	}
}

// Decode decodes one packet into signed, right-justified PCM planes in
// PCMLayout order. The planes are borrowed until the next call.
func (p *PacketDecoder) Decode(packet []byte) (audio.Buffer[int32], error) {
	n, err := p.d.decode(packet)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("%w: empty PCM frame", ErrDecode)
	}
	channels := int(p.d.config.NumChannels)
	for ch := range channels {
		p.block[ch] = p.d.channels[ch][:n:n]
	}
	return audio.Buffer[int32](p.block[:channels:channels]), nil
}
