// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

import (
	"fmt"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/truehd/header"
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
	parser header.Parser
	layers [header.MaxSubstreams]channelLayer
	output [matrixSlots][maxSamples]int32
	planes [matrixSlots][]int32
	format audio.Format
	mask   uint8
	err    error
}

// Decode consumes one access unit, returning its borrowed planar PCM.
// The planes are valid until the next Decode. An error is terminal for this
// decoder because later access units can depend on the damaged predictor.
func (d *Decoder) Decode(data []byte) (audio.Buffer[int32], error) {
	if d.err != nil {
		return nil, d.err
	}
	block, err := d.decode(data)
	d.err = err
	return block, err
}

// PCMFormat describes the decoded output after the first successful Decode.
func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *Decoder) decode(data []byte) (audio.Buffer[int32], error) {
	unit, err := d.parser.Parse(data)
	if err != nil {
		return nil, err
	}
	mask := d.mask
	format := d.format
	if unit.MajorSync {
		mask, format.Layout, err = nativePresentation(unit)
		if err != nil {
			return nil, err
		}
		format.RateHz = unit.Format.SampleRate
		format.Encoding = audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		}
		if d.format.RateHz != 0 && !d.format.Equal(format) {
			return nil, fmt.Errorf("%w: PCM format changed", header.ErrUnsupported)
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
			return nil, fmt.Errorf("%w: restart outside a major sync", header.ErrUnsupported)
		}
		if err := d.decodeLayer(i, mask, top, substream, frames); err != nil {
			return nil, fmt.Errorf("TrueHD substream %d: %w", i, err)
		}
	}
	d.format = format
	d.mask = mask
	frames -= d.layers[top].zeroSamples
	for ch := range d.format.Layout {
		d.planes[ch] = d.output[ch][:frames:frames]
	}
	return audio.Buffer[int32](d.planes[:len(d.format.Layout)]), nil
}

type channelLayer struct {
	restart     header.RestartHeader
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

func (s *channelLayer) begin(restart header.RestartHeader) {
	*s = channelLayer{
		restart:   restart,
		guards:    0xff,
		blockSize: 8,
		seed:      restart.DitherSeed,
	}
	for ch := range s.channels {
		s.channels[ch].huffLSBs = 24
	}
}

func (d *Decoder) decodeLayer(index int, mask uint8, top int, stream header.Substream, frames int) error {
	layer := &d.layers[index]
	layer.zeroSamples = 0
	r := header.BitReader{Data: stream.Payload}
	for decoded := 0; ; {
		hasHeader := r.Read(1) != 0
		if hasHeader && r.Read(1) != 0 {
			if decoded != 0 || !stream.HasRestart {
				return fmt.Errorf("%w: restart inside an access unit", header.ErrUnsupported)
			}
			if stream.Restart.ErrorProtection {
				return fmt.Errorf("%w: block-level error protection", header.ErrUnsupported)
			}
			r.Position = stream.Restart.BlockHeaderBit
			layer.begin(stream.Restart)
		}
		if hasHeader {
			if err := layer.readBlockHeader(&r, frames); err != nil {
				return err
			}
		}
		end := decoded + layer.blockSize
		if r.Short || layer.blockSize == 0 || end > frames {
			return fmt.Errorf("%w: block does not fit its access unit", header.ErrMalformed)
		}
		if decoded == 0 && index == top && layer.restart.SyncWord == header.RestartSyncB {
			layer.prepareDither(frames)
		}
		if err := d.decodeBlock(&r, index, mask, top, decoded, end); err != nil {
			return err
		}
		decoded = end
		last := r.Read(1) != 0
		if r.Short || last != (decoded == frames) {
			return fmt.Errorf("%w: substream block count does not match the access unit", header.ErrMalformed)
		}
		if last {
			break
		}
	}
	r.Position = (r.Position + 15) &^ 15
	if r.Position == len(r.Data)*8 {
		return nil
	}
	if len(r.Data)*8-r.Position != 32 || r.Read(18) != 0x348d3 {
		return fmt.Errorf("%w: invalid substream terminator", header.ErrMalformed)
	}
	if r.Read(1) != 0 {
		layer.zeroSamples = int(r.Read(13))
		if layer.zeroSamples >= frames {
			return fmt.Errorf("%w: terminator padding exceeds the access unit", header.ErrMalformed)
		}
	} else if r.Read(13) != 0x1234 {
		return fmt.Errorf("%w: invalid substream terminator", header.ErrMalformed)
	}
	return nil
}
