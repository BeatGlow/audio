package dts

import (
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Decoder reconstructs PCM from a supported DTS Core or XLL stream.
type Decoder struct {
	core    *coreDecoder
	format  pcmformat.Format
	samples []int32
	planes  [8][]int32
}

// NewDecoder inspects the first packet of a DTS stream. Pass the first
// packet to Decode to reconstruct its samples.
func NewDecoder(packet []byte) (*Decoder, error) {
	f, err := ParsePacket(packet)
	if err != nil {
		return nil, err
	}
	if len(f.XLL) == 0 && len(f.Core) != 0 {
		if _, _, err := readCoreCoding(f); err != nil {
			return nil, err
		}
		return &Decoder{format: coreOutputFormat(f), core: new(coreDecoder)}, nil
	}
	if err = f.decodeProfile(); err != nil {
		return nil, err
	}
	return &Decoder{format: f.Fmt}, nil
}

// PCMFormat returns the rate, sample encoding and speaker order for Decode.
func (d *Decoder) PCMFormat() pcmformat.Format { return d.format.Clone() }

// Decode reconstructs one DTS packet. The PCM planes are borrowed until the
// next Decode call and use the order reported by PCMFormat.
func (d *Decoder) Decode(packet []byte) (codecpcm.Block, error) {
	f, err := ParsePacket(packet)
	if err != nil {
		return codecpcm.Block{}, err
	}
	if d.core != nil {
		if len(f.XLL) != 0 || len(f.Core) == 0 || !d.format.Equal(coreOutputFormat(f)) {
			return codecpcm.Block{}, fmt.Errorf("%w: DTS Core format changed", ErrUnsupported)
		}
		return d.core.decode(f)
	}
	if !d.format.Equal(f.Fmt) {
		return codecpcm.Block{}, f.lossless.precision.wrap(fmt.Errorf("%w: XLL PCM format changed", ErrUnsupported))
	}
	if err = f.decodeProfile(); err != nil {
		return codecpcm.Block{}, err
	}
	return d.decodeXLL(f)
}

func (f Frame) decodeProfile() error {
	plan := &f.lossless
	if f.CoreDependent {
		return plan.precision.wrap(fmt.Errorf("%w: XLL residual requires bit-exact DTS Core PCM", ErrUnsupported))
	}
	if plan.mixedPrecision {
		return plan.precision.wrap(fmt.Errorf("%w: mixed XLL channel-set PCM precisions", ErrUnsupported))
	}
	if plan.precision.setCount != 1 || plan.scalable ||
		plan.bandCRC != 0 || plan.firstSet.downmix || plan.firstSet.storage > 24 {
		return plan.precision.wrap(fmt.Errorf("%w: XLL requires one independent, unsplit PCM channel set", ErrUnsupported))
	}
	return nil
}

func (d *Decoder) decodeXLL(f Frame) (codecpcm.Block, error) {
	plan := f.lossless
	set := plan.firstSet
	band, err := parseLosslessBand(set.band, set.channels)
	if err != nil {
		return codecpcm.Block{}, err
	}
	length := set.channels * f.Samples
	d.samples = slices.Grow(d.samples[:0], length)[:length]
	planes := codecpcm.Planes(d.planes[:set.channels], d.samples, f.Samples, f.Samples)
	width := 3
	switch {
	case set.storage > 16:
		width = 5
	case set.storage > 8:
		width = 4
	}
	navi := bitsIn(plan.navigation)
	state := xllSegmentCoding{}
	next := 0
	for start := 0; start < f.Samples; start += plan.samplesPerSegment {
		size := int(navi.read(plan.sizeWidth)) + 1
		segment := plan.segmentBytes[next : next+size]
		next += size
		if err := state.unpack(segment, width, start, plan.samplesPerSegment, band, planes); err != nil {
			return codecpcm.Block{}, err
		}
	}
	shift := set.storage - set.pcmBits
	limit := int32(1) << (set.storage - 1)
	var original [8][]int32
	for i, output := range planes {
		if err := inverseXLLPrediction(output, band.reflection[i][:band.adaptiveOrder[i]], band.fixedOrder[i]); err != nil {
			return codecpcm.Block{}, err
		}
		for n, value := range output {
			if value < -limit || value >= limit {
				return codecpcm.Block{}, fmt.Errorf("%w: XLL PCM exceeds its storage width", ErrInvalid)
			}
			output[n] = value >> shift
		}
		original[band.original[i]] = output
	}
	for i, speaker := range f.Fmt.Layout {
		if set.channels == 1 {
			planes[i] = original[0]
			break
		}
		for _, desc := range speakerPositions {
			if desc.label == speaker {
				plane := bits.OnesCount32(set.mask & ((set.mask & desc.mask) - 1))
				planes[i] = original[plane]
				break
			}
		}
	}
	return codecpcm.Block{Int32: planes}, nil
}

type losslessBand struct {
	original      [8]int
	adaptiveOrder [8]int
	fixedOrder    [8]int
	reflection    [8][15]int8
}

// Table 8-4, low frequency band portion of the channel-set sub-header.
func parseLosslessBand(r bitReader, channels int) (losslessBand, error) {
	var band losslessBand
	for i := range channels {
		band.original[i] = i
	}
	if r.flag() {
		width := bits.Len(uint(channels - 1))
		var used uint32
		for i := range channels {
			j := int(r.read(width))
			if j >= channels || used&(1<<j) != 0 {
				return losslessBand{}, fmt.Errorf("%w: invalid XLL channel permutation", ErrInvalid)
			}
			used |= 1 << j
			band.original[i] = j
		}
		for range channels / 2 {
			if r.flag() && r.read(7) != 0 {
				return losslessBand{}, fmt.Errorf("%w: XLL pairwise decorrelation coefficients", ErrUnsupported)
			}
		}
	}
	for i := range channels {
		band.adaptiveOrder[i] = int(r.read(4))
	}
	for i := range channels {
		if band.adaptiveOrder[i] == 0 {
			band.fixedOrder[i] = int(r.read(2))
		}
	}
	for i := range channels {
		for j := range band.adaptiveOrder[i] {
			band.reflection[i][j] = int8(signedResidual(r.read(8)))
		}
	}
	if r.err != nil {
		return losslessBand{}, fmt.Errorf("%w: incomplete XLL low-band channel parameters", ErrInvalid)
	}
	return band, nil
}

type xllCodingParameter struct {
	rice  bool
	first int
	rest  int
}

type xllSegmentCoding struct {
	common     bool
	parameters [8]xllCodingParameter
}

// Section 8.5.2.2–3. The first segment codes the predictor warm-up
// samples with a separate parameter. Later segments can reuse the parameters
// of the previous segment and continue the same reconstruction.
func (s *xllSegmentCoding) unpack(segment []byte, width, offset, count int, band losslessBand, planes [][]int32) error {
	r := bitsIn(segment)
	reuse := offset != 0 && r.flag()
	if !reuse {
		s.common = r.flag()
		paramCount := len(planes)
		if s.common {
			paramCount = 1
		}
		for index := range paramCount {
			rice := r.flag()
			if rice && !s.common && r.flag() {
				return fmt.Errorf("%w: hybrid XLL Rice coding", ErrUnsupported)
			}
			s.parameters[index] = xllCodingParameter{rice: rice}
		}
		for index := range paramCount {
			p := &s.parameters[index]
			if offset == 0 {
				p.first = xllEntropyWidth(&r, width, p.rice)
			}
			p.rest = xllEntropyWidth(&r, width, p.rice)
		}
	}
	commonWarmup := 0
	if offset == 0 && s.common {
		for i := range len(planes) {
			commonWarmup = max(commonWarmup, band.adaptiveOrder[i])
		}
	}
	for i, plane := range planes {
		index, warmup := i, 0
		if offset == 0 {
			warmup = band.adaptiveOrder[i]
		}
		if s.common {
			index, warmup = 0, commonWarmup
		}
		if warmup > count {
			return fmt.Errorf("%w: XLL warm-up exceeds segment", ErrInvalid)
		}
		p := s.parameters[index]
		destination := plane[offset : offset+count]
		readXLLResiduals(&r, destination[:warmup], p.first, p.rice)
		readXLLResiduals(&r, destination[warmup:], p.rest, p.rice)
		if r.err != nil {
			return fmt.Errorf("%w: incomplete XLL residuals: %w", ErrInvalid, r.err)
		}
	}
	remaining := r.end - r.pos
	if remaining >= 8 || r.read(remaining) != 0 {
		return fmt.Errorf("%w: invalid XLL segment padding or extent", ErrInvalid)
	}
	return nil
}

func xllEntropyWidth(r *bitReader, bits int, rice bool) int {
	width := int(r.read(bits))
	if !rice && width > 0 {
		width++
	}
	return width
}

func readXLLResiduals(r *bitReader, dst []int32, width int, rice bool) {
	if !rice {
		for i := range dst {
			dst[i] = signedResidual(r.read(width))
		}
		return
	}
	for i := range dst {
		var quotient uint32
		for !r.flag() {
			if r.err != nil {
				return
			}
			if quotient == math.MaxUint32>>width {
				r.err = fmt.Errorf("XLL Rice code overflows a residual")
				return
			}
			quotient++
		}
		dst[i] = signedResidual(quotient<<width | r.read(width))
	}
}

func signedResidual(code uint32) int32 { return int32(code>>1) ^ -int32(code&1) }
