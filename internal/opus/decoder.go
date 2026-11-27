// Package opus decodes elementary Opus packets to borrowed planar PCM.
package opus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio/internal/codecpcm"
	pion "github.com/BeatGlow/audio/internal/opus/pion"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	sampleRate      = 48000
	maxPacketFrames = sampleRate * 120 / 1000
	silentChannel   = 255
)

var (
	ErrMalformed   = errors.New("malformed Opus data")
	ErrUnsupported = errors.New("unsupported Opus format")
)

// Decoder decodes a single Opus elementary stream to 48 kHz Float32 PCM.
// A Decoder is used by one goroutine at a time. The caller applies trimming
// from the container timeline.
type Decoder struct {
	format   pcmformat.Format
	decoder  pion.Decoder
	preSkip  int64
	gain     float32
	mapping  [2]uint8
	channels int
	coded    int
	packed   [2 * maxPacketFrames]float32
	samples  [2][maxPacketFrames]float32
	planes   [2][]float32
	err      error
}

// NewDecoder uses the OpusHead identification header, supplied by a
// Matroska track as CodecPrivate.
func NewDecoder(head []byte) (*Decoder, error) {
	if len(head) < 19 || string(head[:8]) != "OpusHead" {
		return nil, fmt.Errorf("%w: missing identification header", ErrMalformed)
	}
	if head[8]&0xf0 != 0 {
		return nil, fmt.Errorf("%w: identification header version %d", ErrUnsupported, head[8])
	}
	channels := int(head[9])
	if channels == 0 || head[18] == 0 && channels > 2 {
		return nil, fmt.Errorf("%w: channel count %d", ErrMalformed, channels)
	}
	if channels > 2 {
		return nil, fmt.Errorf("%w: %d-channel Opus", ErrUnsupported, channels)
	}
	mapping, coded, err := channelMapping(head, channels)
	if err != nil {
		return nil, err
	}
	decoder, err := pion.NewDecoderWithOutput(sampleRate, coded)
	if err != nil {
		return nil, err
	}
	return &Decoder{
		format: pcmformat.Format{
			RateHz:   sampleRate,
			Layout:   codecpcm.Layout(channels, 0),
			Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32},
		},
		decoder:  decoder,
		preSkip:  int64(binary.LittleEndian.Uint16(head[10:])),
		gain:     float32(math.Pow(10, float64(int16(binary.LittleEndian.Uint16(head[16:])))/5120)),
		mapping:  mapping,
		channels: channels,
		coded:    coded,
	}, nil
}

func channelMapping(head []byte, channels int) ([2]uint8, int, error) {
	mapping := [2]uint8{0, 1}
	family := head[18]
	if family == 0 {
		return mapping, channels, nil
	}
	if family != 1 && family != 255 {
		return mapping, 0, fmt.Errorf("%w: channel mapping family %d", ErrUnsupported, family)
	}
	if len(head) < 21+channels {
		return mapping, 0, fmt.Errorf("%w: truncated channel mapping", ErrMalformed)
	}
	streams, coupled := int(head[19]), int(head[20])
	coded := streams + coupled
	if streams == 0 || coupled > streams || coded > 255 {
		return mapping, 0, fmt.Errorf("%w: invalid channel mapping stream counts", ErrMalformed)
	}
	if streams != 1 {
		return mapping, 0, fmt.Errorf("%w: %d elementary streams", ErrUnsupported, streams)
	}
	for i, channel := range head[21 : 21+channels] {
		if channel != silentChannel && int(channel) >= coded {
			return mapping, 0, fmt.Errorf("%w: channel mapping index %d", ErrMalformed, channel)
		}
		mapping[i] = channel
	}
	return mapping, coded, nil
}

func (d *Decoder) PCMFormat() pcmformat.Format { return d.format.Clone() }

// PreSkip reports the OpusHead delay at the output sample rate. The caller
// applies the container's delay once, even when both headers carry it.
func (d *Decoder) PreSkip() int64 { return d.preSkip }

// Decode returns Float32 planes valid until the next call. A decode error
// leaves the stream terminal because later packets may depend on its state.
func (d *Decoder) Decode(packet []byte) (codecpcm.Block, error) {
	if d.err != nil {
		return codecpcm.Block{}, d.err
	}
	count, err := d.decoder.DecodeToFloat32(packet, d.packed[:d.coded*maxPacketFrames])
	if err != nil || count <= 0 || count > maxPacketFrames {
		if err == nil {
			err = fmt.Errorf("decoded frame count %d", count)
		}
		d.err = fmt.Errorf("%w: %w", ErrMalformed, err)
		return codecpcm.Block{}, d.err
	}
	for ch, source := range d.mapping[:d.channels] {
		out := d.samples[ch][:count:count]
		if source == silentChannel {
			clear(out)
		} else {
			src := int(source)
			for i := range out {
				out[i] = d.packed[i*d.coded+src] * d.gain
			}
		}
		d.planes[ch] = out
	}
	return codecpcm.Block{Float32: d.planes[:d.channels:d.channels]}, nil
}
