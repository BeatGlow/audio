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
	core       *coreDecoder
	xllCore    *fixedCoreDecoder
	format     pcmformat.Format
	samples    []int32
	lsbs       []int32
	planes     [8][]int32
	xllPending []byte
	xllDelay   uint32
	xllStarted bool
}

// NewDecoder inspects the first packet of a DTS stream. Pass the first
// packet to Decode to reconstruct its samples.
func NewDecoder(packet []byte) (*Decoder, error) {
	f, err := parseDecoderPacket(packet)
	if err != nil {
		return nil, err
	}
	if len(f.XLL) == 0 && len(f.Core) != 0 {
		if _, _, err := readCoreCoding(f); err != nil {
			return nil, err
		}
		return &Decoder{format: coreOutputFormat(f), core: new(coreDecoder)}, nil
	}
	delay := f.asset.delay
	if f.asset.syncAt < 0 {
		return nil, fmt.Errorf("%w: first XLL packet has no synchronization point", ErrUnsupported)
	}
	f, err = f.parseXLL(f.XLL[f.asset.syncAt:], delay != 0)
	if err != nil {
		return nil, err
	}
	if err = f.decodeProfile(); err != nil {
		return nil, err
	}
	if f.CoreDependent {
		core, err := residualCoreFrame(&f)
		if err != nil {
			return nil, err
		}
		if _, _, err := readCoreCoding(core); err != nil {
			return nil, err
		}
	}
	return &Decoder{format: f.Fmt, xllDelay: delay}, nil
}

// PCMFormat returns the rate, sample encoding and speaker order for Decode.
func (d *Decoder) PCMFormat() pcmformat.Format { return d.format.Clone() }

// Decode reconstructs one DTS packet. The PCM planes are borrowed until the
// next Decode call and use the order reported by PCMFormat.
func (d *Decoder) Decode(packet []byte) (codecpcm.Block, error) {
	f, err := parseDecoderPacket(packet)
	if err != nil {
		return codecpcm.Block{}, err
	}
	if d.core != nil {
		if len(f.XLL) != 0 || len(f.Core) == 0 || !d.format.Equal(coreOutputFormat(f)) {
			return codecpcm.Block{}, fmt.Errorf("%w: DTS Core format changed", ErrUnsupported)
		}
		return d.core.decode(f)
	}
	if len(f.XLL) == 0 {
		return codecpcm.Block{}, fmt.Errorf("%w: XLL stream changed to Core", ErrUnsupported)
	}
	return d.decodeXLLPacket(f)
}

func (f *Frame) decodeProfile() error {
	plan := &f.lossless
	if plan.precision.setCount == 0 {
		return fmt.Errorf("%w: packet does not contain XLL channel sets", ErrUnsupported)
	}
	if plan.bandCRC != 0 {
		return plan.precision.wrap(fmt.Errorf("%w: XLL band checksums", ErrUnsupported))
	}
	for _, set := range plan.sets[:plan.precision.setCount] {
		if set.storage > 24 {
			return plan.precision.wrap(fmt.Errorf("%w: XLL channel-set storage width above 24 bits", ErrUnsupported))
		}
	}
	if err := plan.configureDownmix(f.Fmt.Encoding.Bits); err != nil {
		return plan.precision.wrap(err)
	}
	return nil
}

type xllSetDecoder struct {
	band   losslessBand
	coding xllSegmentCoding
	planes [][]int32
	lsbs   [][]int32
	width  int
}

func (d *Decoder) decodeXLL(f *Frame) (codecpcm.Block, error) {
	plan := &f.lossless
	sets := plan.sets[:plan.precision.setCount]
	channels := len(f.Fmt.Layout)
	length := channels * f.Samples
	d.samples = slices.Grow(d.samples[:0], length)[:length]
	var storage [maxMappedAssetChannels][]int32
	planes := codecpcm.Planes(storage[:channels], d.samples, f.Samples, f.Samples)
	var lowStorage [maxMappedAssetChannels][]int32
	if plan.scalable {
		d.lsbs = slices.Grow(d.lsbs[:0], length)[:length]
		codecpcm.Planes(lowStorage[:channels], d.lsbs, f.Samples, f.Samples)
	}
	var states [maxMappedAssetChannels]xllSetDecoder
	first := 0
	for i := range sets {
		set := &sets[i]
		band, err := parseLosslessBand(set, plan)
		if err != nil {
			return codecpcm.Block{}, fmt.Errorf("XLL channel set %d: %w", i, err)
		}
		last := first + set.channels
		states[i] = xllSetDecoder{band: band, planes: planes[first:last], width: xllABITWidth(set.storage, len(sets))}
		if band.lsbBytes > 0 {
			states[i].lsbs = lowStorage[first:last]
		}
		first = last
	}
	// Single-band NAVI and payload entries are interleaved by segment, then
	// by channel set. Each set can reuse its own preceding coding state.
	navi := bitsIn(plan.navigation)
	next := 0
	for start := 0; start < f.Samples; start += plan.samplesPerSegment {
		for i := range sets {
			state := &states[i]
			size := int(navi.read(plan.sizeWidth)) + 1
			segment := plan.segmentBytes[next : next+size]
			next += size
			if err := state.unpack(segment, start, plan.samplesPerSegment); err != nil {
				return codecpcm.Block{}, fmt.Errorf("XLL channel set %d: %w", i, err)
			}
		}
	}
	var speakers [32][]int32
	for i := range sets {
		state := &states[i]
		if err := state.restorePCM(&sets[i], f.Fmt.Encoding.Bits, plan.scalable, &speakers); err != nil {
			return codecpcm.Block{}, fmt.Errorf("XLL channel set %d: %w", i, err)
		}
	}
	var coreState fixedCoreDecoder
	corePresent, leadIn, err := d.addResidualCore(f, states[:len(sets)], &speakers, &coreState)
	if err != nil {
		return codecpcm.Block{}, err
	}
	if !leadIn {
		plan.downmix.restore(&speakers, f.Fmt.Encoding.Bits)
	}
	// Scalable samples can exceed the declared precision before inverse
	// downmix. Preserve those values in the matrix and clip the output PCM.
	limit := int32(1) << (f.Fmt.Encoding.Bits - 1)
	for _, plane := range planes {
		for i, sample := range plane {
			plane[i] = max(-limit, min(limit-1, sample))
		}
	}
	if corePresent {
		if d.xllCore == nil {
			d.xllCore = new(fixedCoreDecoder)
		}
		*d.xllCore = coreState
	} else {
		d.xllCore = nil
	}
	for i, speaker := range f.Fmt.Layout {
		if speaker == pcmformat.Mono {
			d.planes[i] = speakers[bits.TrailingZeros32(speakerC)]
			continue
		}
		for _, desc := range speakerPositions {
			if desc.label == speaker {
				d.planes[i] = speakers[bits.TrailingZeros32(plan.channelMask&desc.mask)]
				break
			}
		}
	}
	return codecpcm.Block{Int32: d.planes[:channels]}, nil
}

// Table 8-4 widens the ABIT coding fields for narrower storage units when
// the frame carries more than one channel set.
func xllABITWidth(storage, sets int) int {
	width := 3
	switch {
	case storage > 16:
		width = 5
	case storage > 8:
		width = 4
	}
	if sets > 1 && width < 5 {
		width++
	}
	return width
}

func (s *xllSetDecoder) restorePCM(set *losslessSet, assetBits int, scalable bool, speakers *[32][]int32) error {
	padding := set.storage - set.pcmBits
	promote := assetBits - set.pcmBits
	storedLimit := int32(1) << (set.storage - 1)
	var original [maxMappedAssetChannels][]int32
	for i, output := range s.planes {
		if err := inverseXLLPrediction(output, s.band.reflection[i][:s.band.adaptiveOrder[i]], s.band.fixedOrder[i]); err != nil {
			return err
		}
	}
	if err := s.band.restorePairs(s.planes); err != nil {
		return err
	}
	for i, output := range s.planes {
		channel := s.band.original[i]
		params := s.band.scalable[channel]
		residual := set.residual&(1<<channel) != 0
		for n, value := range output {
			var pcm int64
			if scalable {
				// The LSBs use original channel order. Assembling both
				// parts yields a sample at the set's declared precision.
				pcm = int64(value) << params.shift
				if params.width != 0 {
					pcm += int64(s.lsbs[channel][n]) << params.adjust
				}
			} else {
				if !residual && (value < -storedLimit || value >= storedLimit) {
					return fmt.Errorf("%w: XLL PCM exceeds its storage width", ErrInvalid)
				}
				pcm = int64(value >> padding)
			}
			// Intermediate samples are held at asset precision through
			// Core and matrix reconstruction.
			if pcm < int64(math.MinInt32)>>promote || pcm > int64(math.MaxInt32)>>promote {
				return fmt.Errorf("%w: XLL residual exceeds intermediate precision", ErrInvalid)
			}
			output[n] = int32(pcm) << promote
		}
		original[channel] = output
	}
	mask := set.mask
	for i := range set.channels {
		speakers[bits.TrailingZeros32(mask)] = original[i]
		mask &= mask - 1
	}
	return nil
}

type losslessBand struct {
	original      [8]int
	pairwise      [maxMappedAssetChannels / 2]int8
	adaptiveOrder [8]int
	fixedOrder    [8]int
	reflection    [8][15]int8
	lsbBytes      int
	scalable      [maxMappedAssetChannels]xllScalableChannel
}

// Table 8-4, low frequency band portion of the channel-set sub-header.
func parseLosslessBand(set *losslessSet, plan *losslessPlan) (losslessBand, error) {
	r, channels := set.band, set.channels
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
		for i := range channels / 2 {
			if r.flag() {
				band.pairwise[i] = int8(signedResidual(r.read(7)))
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
	if plan.scalable {
		if err := band.readScalable(&r, channels, set.pcmBits, plan); err != nil {
			return losslessBand{}, err
		}
	}
	return band, nil
}

// Apply the signed Q3 coefficients in bitstream order before restoring
// speaker order, following the inverse operation in §8.5.5.
func (b *losslessBand) restorePairs(planes [][]int32) error {
	for pair, coefficient := range b.pairwise[:len(planes)/2] {
		if coefficient == 0 {
			continue
		}
		basis, target := planes[2*pair], planes[2*pair+1]
		for n, sample := range basis {
			correction := (int64(coefficient)*int64(sample) + 4) >> 3
			value := int64(target[n]) + correction
			if value < math.MinInt32 || value > math.MaxInt32 {
				return fmt.Errorf("%w: XLL pairwise reconstruction overflow", ErrInvalid)
			}
			target[n] = int32(value)
		}
	}
	return nil
}

type xllCodingParameter struct {
	rice          bool
	first         int
	rest          int
	isolatedWidth int
}

type xllSegmentCoding struct {
	common     bool
	parameters [8]xllCodingParameter
}

// Section 8.5.2.2–3. The first segment codes the predictor warm-up
// samples with a separate parameter. Later segments can reuse the parameters
// of the previous segment and continue the same reconstruction.
func (s *xllSegmentCoding) unpack(segment []byte, width, offset, count int, band *losslessBand, planes [][]int32) error {
	r := bitsIn(segment)
	reuse := offset != 0 && r.flag()
	if !reuse {
		s.common = r.flag()
		paramCount := len(planes)
		if s.common {
			paramCount = 1
		}
		for index := range paramCount {
			p := xllCodingParameter{rice: r.flag()}
			if p.rice && !s.common && r.flag() {
				p.isolatedWidth = int(r.read(width)) + 1
			}
			s.parameters[index] = p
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
		if p.isolatedWidth == 0 {
			readXLLResiduals(&r, destination[warmup:], p.rest, p.rice)
		} else if err := readXLLHybridResiduals(&r, destination[warmup:], bits.Len(uint(count-1)), p); err != nil {
			return err
		}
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

// Section 8.5.2.3 lists isolated positions relative to the end of the
// predictor warm-up. Reuse the residual buffer to mark them before decoding.
func readXLLHybridResiduals(r *bitReader, dst []int32, locationBits int, p xllCodingParameter) error {
	clear(dst)
	for range r.read(locationBits) {
		position := int(r.read(locationBits))
		if r.err != nil {
			return fmt.Errorf("%w: incomplete XLL hybrid Rice positions: %w", ErrInvalid, r.err)
		}
		if position >= len(dst) || dst[position] != 0 {
			return fmt.Errorf("%w: invalid XLL hybrid Rice position %d", ErrInvalid, position)
		}
		dst[position] = 1
	}
	start := 0
	for i, marker := range dst {
		if marker != 0 {
			readXLLResiduals(r, dst[start:i], p.rest, true)
			dst[i] = signedResidual(r.read(p.isolatedWidth))
			start = i + 1
		}
	}
	readXLLResiduals(r, dst[start:], p.rest, true)
	return nil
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
