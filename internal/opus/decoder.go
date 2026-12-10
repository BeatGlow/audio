// Package opus decodes Opus packets.
package opus

import (
	"bytes"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	pion "github.com/BeatGlow/audio/internal/opus/pion"
	"github.com/BeatGlow/audio/internal/xiph"
)

// SeekPreRoll is the number of decoded frames needed before an Opus seek target.
const SeekPreRoll = 7680

const (
	sampleRate      = 48000
	maxPacketFrames = sampleRate * 120 / 1000
)

var (
	ErrMalformed   = xiph.ErrMalformed
	ErrUnsupported = xiph.ErrUnsupported
)

// Decoder decodes Opus to 48 kHz Float32 PCM. A Decoder is used by one
// goroutine at a time. The caller applies trimming from the container timeline.
type Decoder struct {
	format  audio.Format
	streams []pion.Decoder
	coupled int
	preSkip int64
	gain    float32
	mapping []byte
	packed  []float32
	samples []float32
	planes  audio.Buffer[float32]
	err     error
}

// NewDecoder uses the OpusHead identification header, supplied by a
// Matroska track as CodecPrivate.
func NewDecoder(head []byte) (*Decoder, error) {
	h, err := xiph.ParseHead(head)
	if err != nil {
		return nil, err
	}
	channels, streams, coupled := h.Channels, h.Streams, h.Coupled
	decoders := make([]pion.Decoder, streams)
	for i := range decoders {
		width := 1
		if i < coupled {
			width = 2
		}
		decoders[i], err = pion.NewDecoderWithOutput(sampleRate, width)
		if err != nil {
			return nil, err
		}
	}
	return &Decoder{
		format: audio.Format{
			RateHz: sampleRate,
			Layout: h.Layout(),
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		streams: decoders,
		coupled: coupled,
		preSkip: h.PreSkip,
		gain:    float32(math.Pow(10, float64(h.Gain)/5120)),
		mapping: bytes.Clone(h.Mapping),
		packed:  make([]float32, (streams+coupled)*maxPacketFrames),
		samples: make([]float32, channels*maxPacketFrames),
		planes:  make(audio.Buffer[float32], channels),
	}, nil
}

func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreSkip reports the OpusHead delay at the output sample rate. The caller
// applies the container's delay once, even when both headers carry it.
func (d *Decoder) PreSkip() int64 { return d.preSkip }

// Decode returns Float32 planes valid until the next call. A decode error
// leaves the stream terminal because later packets may depend on its state.
func (d *Decoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if d.err != nil {
		return nil, d.err
	}
	count, err := d.decodeStreams(packet)
	if err != nil {
		d.err = fmt.Errorf("%w: %w", ErrMalformed, err)
		return nil, d.err
	}
	for ch, source := range d.mapping {
		start := ch * maxPacketFrames
		out := d.samples[start : start+count : start+count]
		if source == xiph.SilentChannel {
			clear(out)
		} else {
			index := int(source)
			offset, step := index*maxPacketFrames, 1
			if index < 2*d.coupled {
				offset, step = (index&^1)*maxPacketFrames+index%2, 2
			}
			for i := range out {
				out[i] = d.packed[offset+i*step] * d.gain
			}
		}
		d.planes[ch] = out
	}
	return d.planes, nil
}

func (d *Decoder) decodeStreams(packet []byte) (int, error) {
	var frames, offset int
	for i := range d.streams {
		width := 1
		if i < d.coupled {
			width = 2
		}
		end := offset + width*maxPacketFrames
		out := d.packed[offset:end]
		offset = end

		var count int
		var err error
		if i == len(d.streams)-1 {
			count, err = d.streams[i].DecodeToFloat32(packet, out)
		} else {
			var consumed int
			count, consumed, err = d.streams[i].DecodeSelfDelimitedToFloat32(packet, out)
			packet = packet[consumed:]
		}
		if err != nil {
			return 0, fmt.Errorf("stream %d: %w", i, err)
		}
		if count <= 0 || count > maxPacketFrames {
			return 0, fmt.Errorf("stream %d: invalid decoded frame count %d", i, count)
		}
		if i == 0 {
			frames = count
		} else if count != frames {
			return 0, fmt.Errorf("stream %d: decoded %d frames, want %d", i, count, frames)
		}
	}
	return frames, nil
}
