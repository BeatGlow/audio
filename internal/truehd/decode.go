// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

import (
	"fmt"
	"math/bits"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	maxSamples  = 160
	matrixSlots = 16
	sampleLimit = 1 << 23
)

// Decoder reconstructs the highest channel-based presentation of an FBA
// stream, including the channel-based presentation in Atmos streams.
// It reconstructs restart syntax A and B. Its zero value starts at a major
// sync.
type Decoder struct {
	parser Parser
	layers [maxSubstreams]channelLayer
	output [matrixSlots][maxSamples]int32
	planes [matrixSlots][]int32
	format pcmformat.Format
	mask   uint8
	err    error
}

// Decode consumes one access unit, returning its borrowed planar PCM.
// The planes are valid until the next Decode. An error is terminal for this
// decoder because later access units can depend on the damaged predictor.
func (d *Decoder) Decode(data []byte) (codecpcm.Block, error) {
	if d.err != nil {
		return codecpcm.Block{}, d.err
	}
	block, err := d.decode(data)
	d.err = err
	return block, err
}

// PCMFormat describes the decoded output after the first successful Decode.
func (d *Decoder) PCMFormat() pcmformat.Format { return d.format.Clone() }

func (d *Decoder) decode(data []byte) (codecpcm.Block, error) {
	unit, err := d.parser.Parse(data)
	if err != nil {
		return codecpcm.Block{}, err
	}
	mask := d.mask
	format := d.format
	if unit.MajorSync {
		mask, format.Layout, err = nativePresentation(unit)
		if err != nil {
			return codecpcm.Block{}, err
		}
		format.RateHz = unit.Format.SampleRate
		format.Encoding = pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 24}
		if d.format.RateHz != 0 && !d.format.Equal(format) {
			return codecpcm.Block{}, fmt.Errorf("%w: PCM format changed", ErrUnsupported)
		}
	}
	top := bits.Len8(mask) - 1
	frames := unit.Format.SamplesPerAccessUnit
	for i := 0; i <= top; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		substream := unit.Substreams[i]
		if substream.HasRestart && !unit.MajorSync {
			return codecpcm.Block{}, fmt.Errorf("%w: restart outside a major sync", ErrUnsupported)
		}
		if err := d.decodeLayer(i, mask, top, substream, frames); err != nil {
			return codecpcm.Block{}, fmt.Errorf("TrueHD substream %d: %w", i, err)
		}
	}
	d.format = format
	d.mask = mask
	frames -= d.layers[top].zeroSamples
	for ch := range d.format.Layout {
		d.planes[ch] = d.output[ch][:frames:frames]
	}
	return codecpcm.Block{Int32: d.planes[:len(d.format.Layout)]}, nil
}

type channelLayer struct {
	restart     RestartHeader
	guards      uint8
	blockSize   int
	matrices    [matrixSlots]matrix
	matrixCount int
	channels    [matrixSlots]predictor
	outputShift [matrixSlots]int8
	quantiser   [matrixSlots]uint8
	seed        uint32
	dither      [256]int8
	ditherMask  int
	samples     [maxSamples][matrixSlots]int32
	zeroSamples int
}

func (s *channelLayer) begin(restart RestartHeader) {
	*s = channelLayer{
		restart: restart,
		guards:  0xff, blockSize: 8, seed: restart.DitherSeed,
	}
	for ch := range s.channels {
		s.channels[ch].huffLSBs = 24
	}
}

func (d *Decoder) decodeLayer(index int, mask uint8, top int, stream Substream, frames int) error {
	layer := &d.layers[index]
	layer.zeroSamples = 0
	r := bitReader{data: stream.Payload}
	for decoded := 0; ; {
		hasHeader := r.read(1) != 0
		if hasHeader && r.read(1) != 0 {
			if decoded != 0 || !stream.HasRestart {
				return fmt.Errorf("%w: restart inside an access unit", ErrUnsupported)
			}
			if stream.Restart.ErrorProtection {
				return fmt.Errorf("%w: block-level error protection", ErrUnsupported)
			}
			r.pos = stream.Restart.BlockHeaderBit
			layer.begin(stream.Restart)
		}
		if hasHeader {
			if err := layer.readBlockHeader(&r, frames); err != nil {
				return err
			}
		}
		end := decoded + layer.blockSize
		if r.short || layer.blockSize == 0 || end > frames {
			return fmt.Errorf("%w: block does not fit its access unit", ErrMalformed)
		}
		if decoded == 0 && index == top && layer.restart.SyncWord == restartSyncB {
			layer.prepareDither(frames)
		}
		if err := d.decodeBlock(&r, index, mask, top, decoded, end); err != nil {
			return err
		}
		decoded = end
		last := r.read(1) != 0
		if r.short || last != (decoded == frames) {
			return fmt.Errorf("%w: substream block count does not match the access unit", ErrMalformed)
		}
		if last {
			break
		}
	}
	r.pos = (r.pos + 15) &^ 15
	if r.pos == len(r.data)*8 {
		return nil
	}
	if len(r.data)*8-r.pos != 32 || r.read(18) != 0x348d3 {
		return fmt.Errorf("%w: invalid substream terminator", ErrMalformed)
	}
	if r.read(1) != 0 {
		layer.zeroSamples = int(r.read(13))
		if layer.zeroSamples >= frames {
			return fmt.Errorf("%w: terminator padding exceeds the access unit", ErrMalformed)
		}
	} else if r.read(13) != 0x1234 {
		return fmt.Errorf("%w: invalid substream terminator", ErrMalformed)
	}
	return nil
}
