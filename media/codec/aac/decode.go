package aac

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/heaac"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// Pre-roll, in core ticks. AAC-LC overlaps each access unit with the previous
// one, and the decoder needs a few more to match continuous decoding after a
// seek. SBR and PS keep filter and envelope history that settles after about
// a dozen access units.
const (
	preRollLC = 3 * aaclc.SamplesPerFrame
	preRollHE = 16 * aaclc.SamplesPerFrame
)

// floatDecoder is the packet decoder behind a float32 stream.
type floatDecoder interface {
	Decode([]byte) (audio.Buffer[float32], error)
}

type decoder struct {
	ctx    context.Context
	stream media.Stream
	format audio.Format
	he     bool
	core   int // Sampling rate of the configuration.
	float  floatDecoder

	// Boxing a slice in an interface allocates, so the blocks are boxed
	// once. Their plane headers are the decoders' own and keep their place.
	floats     audio.Buffer[float32]
	floatBlock audio.Block
}

var _ media.PreRoller = (*decoder)(nil)

func newDecoder(ctx context.Context, s media.Stream) (*decoder, error) {
	d := &decoder{ctx: ctx, stream: s}
	if err := d.open(); err != nil {
		return nil, err
	}
	return d, nil
}

// open builds the decoders from the stream's AudioSpecificConfig.
func (d *decoder) open() error {
	asc, err := mpeg4audio.ParseASC(d.stream.Config)
	if err != nil {
		return fmt.Errorf("media: aac: %w", formatError(err))
	}
	d.float, d.he = nil, asc.SBR == 1
	d.core = asc.SamplingFrequency
	if d.he {
		// ISO/IEC 14496-3 section 1.6.6 reserves two output channels for a
		// mono SBR core with unspecified PS.
		if asc.AllowsImplicitPS() {
			asc.PS = 1
		}
		packet, err := newPacketDecoder(asc, nil)
		if err != nil {
			return fmt.Errorf("media: aac: %w", err)
		}
		d.float, d.format = packet, packet.PCMFormat()
		return nil
	}
	core, err := heaac.NewCoreDecoder(asc)
	if err != nil {
		return fmt.Errorf("media: aac: %w", formatError(err))
	}
	d.float = &lcDecoder{Decoder: core}
	d.format = core.PCMFormat()
	return nil
}

func (d *decoder) PCMFormat() audio.Format { return d.format.Clone() }

// PreRoll implements media.PreRoller. The pre-roll counts core samples, so it
// scales to the stream's time base when that is not the core rate, as in MP4,
// whose timescale can be the output rate.
func (d *decoder) PreRoll() int64 {
	n := int64(preRollLC)
	if d.he {
		n = preRollHE
	}
	if base := int64(d.stream.TimeBase); base > 0 && d.core > 0 && base != int64(d.core) {
		return (n*base + int64(d.core) - 1) / int64(d.core)
	}
	return n
}

func (d *decoder) Flush(func(audio.Block) error) error { return nil }
func (d *decoder) Close() error                        { return nil }

// Reset restarts the filter history after a seek.
func (d *decoder) Reset() error { return d.open() }

func (d *decoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	block, err := d.float.Decode(p.Data)
	if err != nil {
		return err
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if block.Frames() == 0 {
		return nil
	}
	if len(d.floats) != len(block) || &d.floats[0] != &block[0] {
		d.floats, d.floatBlock = block, block
	}
	return emit(d.floatBlock)
}
