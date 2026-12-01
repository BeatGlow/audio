// Package opus decodes Opus packets to borrowed planar PCM.
package opus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
	pion "github.com/BeatGlow/audio/internal/opus/pion"
)

// SeekPreRoll is the number of decoded frames needed before an Opus seek target.
const SeekPreRoll = 7680

const (
	sampleRate      = 48000
	maxPacketFrames = sampleRate * 120 / 1000
	silentChannel   = 255
)

var (
	ErrMalformed   = errors.New("malformed Opus data")
	ErrUnsupported = errors.New("unsupported Opus format")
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
	if len(head) < 19 || string(head[:8]) != "OpusHead" {
		return nil, fmt.Errorf("%w: missing identification header", ErrMalformed)
	}
	if head[8]&0xf0 != 0 {
		return nil, fmt.Errorf("%w: identification header version %d", ErrUnsupported, head[8])
	}
	channels, family := int(head[9]), head[18]
	if channels == 0 || family == 0 && channels > 2 || family == 1 && channels > 8 {
		return nil, fmt.Errorf("%w: channel count %d for mapping family %d", ErrMalformed, channels, family)
	}
	mapping, streams, coupled, err := channelMapping(head, channels)
	if err != nil {
		return nil, err
	}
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
			Layout: opusLayout(channels, family),
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		streams: decoders,
		coupled: coupled,
		preSkip: int64(binary.LittleEndian.Uint16(head[10:])),
		gain:    float32(math.Pow(10, float64(int16(binary.LittleEndian.Uint16(head[16:])))/5120)),
		mapping: mapping,
		packed:  make([]float32, (streams+coupled)*maxPacketFrames),
		samples: make([]float32, channels*maxPacketFrames),
		planes:  make(audio.Buffer[float32], channels),
	}, nil
}

func channelMapping(head []byte, channels int) (mapping []byte, streams, coupled int, err error) {
	family := head[18]
	if family == 0 {
		return []byte{0, 1}[:channels], 1, channels - 1, nil
	}
	if family != 1 && family != 255 {
		return nil, 0, 0, fmt.Errorf("%w: channel mapping family %d", ErrUnsupported, family)
	}
	if len(head) < 21+channels {
		return nil, 0, 0, fmt.Errorf("%w: truncated channel mapping", ErrMalformed)
	}
	streams, coupled = int(head[19]), int(head[20])
	coded := streams + coupled
	if streams == 0 || coupled > streams || coded > 255 {
		return nil, 0, 0, fmt.Errorf("%w: invalid channel mapping stream counts", ErrMalformed)
	}
	mapping = head[21 : 21+channels]
	for _, channel := range mapping {
		if channel != silentChannel && int(channel) >= coded {
			return nil, 0, 0, fmt.Errorf("%w: channel mapping index %d", ErrMalformed, channel)
		}
	}
	return bytes.Clone(mapping), streams, coupled, nil
}

func opusLayout(channels int, family byte) audio.Layout {
	if family == 255 && channels > 2 {
		// RFC 7845 assigns no speaker positions to family 255. Keep the
		// existing mono and stereo layouts for one- and two-channel callers.
		layout := make(audio.Layout, channels)
		for i := range layout {
			layout[i] = audio.Channel(fmt.Sprintf("channel-%d", i+1))
		}
		return layout
	}
	return SurroundLayout(channels)
}

// SurroundLayout returns the Opus speaker order for mapping families 0 and 1.
func SurroundLayout(channels int) audio.Layout {
	// RFC 7845 Section 5.1.1.2 defines family 1 in Vorbis speaker order.
	switch channels {
	case 3:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight}
	case 5:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight}
	case 6:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	case 7:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackCenter, audio.Subwoofer}
	case 8:
		return audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight, audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}
	default:
		return audio.LayoutFromMask(channels, 0)
	}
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
		if source == silentChannel {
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
