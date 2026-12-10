package dsd

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// packetBytes is the number of bytes per channel in each packet the encoder
// emits.
const packetBytes = 4096

// NewEncoder implements media.EncodeCodec. It encodes PCM at 44.1 or 48 kHz
// times 64, 128, 256, 512 or 1024, as Codec.Multiple says, taking the family from
// the PCM rate, which must divide the DSD rate. Float samples are clipped to
// -1 to 1, and NaN samples are silence.
func (c Codec) NewEncoder(ctx context.Context, pcm audio.Format, o media.EncodeOptions) (media.PacketEncoder, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch c.Multiple {
	case DSD64, DSD128, DSD256, DSD512, DSD1024:
	default:
		return nil, errorf("%w: no encoder for DSD%d", media.ErrUnsupported, c.Multiple)
	}
	base, ok := baseRate(pcm.RateHz)
	if !ok || len(pcm.Layout) == 0 || len(pcm.Layout) > 6 {
		return nil, errorf("%w: DSD requires a supported PCM clock and one to six channels", audio.ErrFormat)
	}
	bitRate := base * c.Multiple
	ratio := bitRate / pcm.RateHz
	if ratio < 1 || bitRate%pcm.RateHz != 0 {
		return nil, errorf("%w: PCM rate %d does not divide DSD rate %d", audio.ErrFormat, pcm.RateHz, bitRate)
	}
	switch pcm.Encoding.Kind {
	case audio.SignedPCM, audio.UnsignedPCM, audio.FloatPCM:
	default:
		return nil, errorf("%w: unsupported PCM representation", audio.ErrFormat)
	}
	channels := len(pcm.Layout)
	e := &encoder{
		ctx: ctx, format: pcm.Clone(), bitRate: bitRate, ratio: ratio, channels: channels,
		multiplier: c.Multiple, known: o.FramesKnown, expected: o.Frames,
		previous: make([]float64, channels), mod: make([]modulator, channels),
		partial: make([]byte, channels), current: make([]float64, channels),
		values: make([]float64, channels), out: make([]byte, packetBytes*channels),
	}
	if e.known {
		if o.Frames < 0 {
			return nil, errorf("%w: %d", media.ErrFrameCount, o.Frames)
		}
		if uint64(o.Frames) > math.MaxUint64/uint64(ratio) {
			return nil, errorf("%w: DSD sample count overflows", media.ErrFrameCount)
		}
		e.samples = uint64(o.Frames) * uint64(ratio)
		blocks := ceilBlocks(e.samples)
		if blocks > uint64(math.MaxInt64-92)/uint64(channels*packetBytes) {
			return nil, errorf("%w: DSF stream size overflows", media.ErrFrameCount)
		}
	}
	return e, nil
}

func baseRate(rate int) (int, bool) {
	if rate < 32000 || rate > 768000 {
		return 0, false
	}
	for _, base := range [...]int{44100, 48000} {
		if base*64%rate == 0 {
			return base, true
		}
	}
	return 0, false
}

func ceilBlocks(samples uint64) uint64 {
	const block = packetBytes * 8
	return (samples + block - 1) / block
}

type modulator struct{ first, second float64 }

type encoder struct {
	ctx        context.Context
	format     audio.Format
	bitRate    int
	ratio      int
	channels   int
	multiplier int
	known      bool
	expected   int64
	samples    uint64 // One-bit samples per channel: declared, then final.
	frames     int64  // PCM frames taken.
	emitted    uint64 // One-bit samples per channel already in packets.

	previous, current, values []float64
	mod                       []modulator
	partial                   []byte
	bitPos                    int
	out                       []byte
	outPos                    int // Bytes per channel buffered in out.
	flushed, closed           bool
}

func (e *encoder) Stream() media.Stream {
	frames := int64(media.NoTime)
	count := int64(0)
	if e.known || e.flushed {
		count = int64(e.samples)
		frames = count
	}
	return media.Stream{
		Codec: ID, NativeID: fmt.Sprintf("DSD%d", e.multiplier), Format: e.format.Clone(),
		DSD:      &media.DSDFormat{RateHz: e.bitRate, Layout: slices.Clone(e.format.Layout), SampleCount: count},
		TimeBase: e.bitRate, Frames: frames,
	}
}

func (e *encoder) Close() error { e.closed = true; return nil }

func (e *encoder) Encode(pcm audio.Block, emit func(media.Packet) error) error {
	if e.closed || e.flushed {
		return errorf("%w", io.ErrClosedPipe)
	}
	switch b := pcm.(type) {
	case audio.Buffer[int32]:
		return encode(e, b, emit)
	case audio.Buffer[uint32]:
		return encode(e, b, emit)
	case audio.Buffer[float32]:
		return encode(e, b, emit)
	case audio.Buffer[float64]:
		return encode(e, b, emit)
	}
	return errorf("%w: PCM block is %T", audio.ErrFormat, pcm)
}

func (e *encoder) Flush(emit func(media.Packet) error) error {
	if e.closed || e.flushed {
		return nil
	}
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if e.known && e.frames != e.expected {
		return errorf("%w: received %d of %d frames", media.ErrFrameCount, e.frames, e.expected)
	}
	if uint64(e.frames) > math.MaxUint64/uint64(e.ratio) {
		return errorf("%w: DSD sample count overflows", media.ErrFrameCount)
	}
	e.samples = uint64(e.frames) * uint64(e.ratio)
	if ceilBlocks(e.samples) > uint64(math.MaxInt64-92)/uint64(e.channels*packetBytes) {
		return errorf("%w: DSF stream size overflows", media.ErrFrameCount)
	}
	if e.bitPos > 0 {
		// The unused low bits of the last byte stay zero.
		e.putByte()
	}
	e.flushed = true
	if e.outPos > 0 {
		return e.packet(emit)
	}
	return nil
}

// putByte moves the partial bytes of all channels into the output.
func (e *encoder) putByte() {
	base := e.outPos * e.channels
	copy(e.out[base:base+e.channels], e.partial)
	clear(e.partial)
	e.outPos++
	e.bitPos = 0
}

func (e *encoder) packet(emit func(media.Packet) error) error {
	duration := min(uint64(e.outPos)*8, e.samples-e.emitted)
	if !e.flushed {
		duration = uint64(e.outPos) * 8
	}
	p := media.Packet{
		Data: e.out[:e.outPos*e.channels], PTS: int64(e.emitted), Duration: int64(duration),
		End: media.NoTime, Sync: true, Offset: -1,
	}
	e.emitted += duration
	e.outPos = 0
	return emit(p)
}

func encode[T audio.Sample](e *encoder, in audio.Buffer[T], emit func(media.Packet) error) error {
	frames := in.Frames()
	if len(in) != e.channels {
		return errorf("%w: encoder requires %d planes", audio.ErrFormat, e.channels)
	}
	for _, plane := range in {
		if len(plane) != frames {
			return errorf("%w: planes have different lengths", audio.ErrFormat)
		}
	}
	if e.known && int64(frames) > e.expected-e.frames {
		return media.ErrFrameCount
	}
	enc := e.format.Encoding
	for frame := range frames {
		if frame&255 == 0 {
			if err := e.ctx.Err(); err != nil {
				return err
			}
		}
		for ch := range e.current {
			e.current[ch] = pcmValue(in[ch][frame], enc)
		}
		first := e.frames == 0 && frame == 0
		for step := range e.ratio {
			fraction := float64(step+1) / float64(e.ratio)
			for ch, value := range e.current {
				if first {
					e.values[ch] = value
				} else {
					e.values[ch] = e.previous[ch] + (value-e.previous[ch])*fraction
				}
			}
			if err := e.modulate(emit); err != nil {
				return err
			}
		}
		copy(e.previous, e.current)
	}
	e.frames += int64(frames)
	return nil
}

func pcmValue[T audio.Sample](sample T, encoding audio.Encoding) float64 {
	switch encoding.Kind {
	case audio.SignedPCM:
		return float64(sample) / math.Ldexp(1, encoding.Bits-1)
	case audio.UnsignedPCM:
		center := math.Ldexp(1, encoding.Bits-1)
		return (float64(sample) - center) / center
	default:
		value := float64(sample)
		if math.IsNaN(value) {
			return 0
		}
		return max(-1, min(1, value))
	}
}

// modulate turns one interpolated sample per channel into one bit per channel.
func (e *encoder) modulate(emit func(media.Packet) error) error {
	for ch, x := range e.values {
		m := &e.mod[ch]
		value := -1.0
		if x+2*m.first+m.second >= 0 {
			value = 1
			e.partial[ch] |= 0x80 >> e.bitPos
		}
		m.first += x - value
		m.second += m.first
	}
	e.bitPos++
	if e.bitPos == 8 {
		e.putByte()
		if e.outPos == packetBytes {
			return e.packet(emit)
		}
	}
	return nil
}
