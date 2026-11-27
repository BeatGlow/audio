package dts

import (
	"fmt"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	maxCoreBlocks   = 128
	maxCorePrimary  = 5
	maxCoreCoded    = maxCorePrimary + 1 // XCh carries one additional coded channel.
	maxCoreChannels = maxCoreCoded + 1   // LFE is synthesized separately.
)

type coreDecoder struct {
	qmf       [maxCoreCoded]coreQMF
	predictor corePredictorHistory
	lfe       coreLFE
	samples   []float32
	planes    [maxCoreChannels][]float32
	scalars   coreScalars
}

type coreCoding struct {
	subframes      int
	syncEveryBlock bool
	perfect        bool
	keepPrediction bool
	timestamp      bool
	auxiliary      bool
	channels       int
	lfe            bool
	planes         [maxCoreCoded]int
	lfePlane       int
	channel        [maxCoreCoded]coreChannelCoding
	xch            bitReader
}

func (c *coreCoding) codedChannels() int {
	if c.xch.data != nil {
		return c.channels + 1
	}
	return c.channels
}

type coreChannelCoding struct {
	bands          int
	scalarBands    int
	allocationBook uint32
	scaleBook      uint32
	transientBook  uint32
	sampleBooks    [10][][2]int16
	adjustment     [10]float64
}

// Table 5-4 lists the primary channels in coded order.
var corePrimaryOrder = [...][maxCorePrimary]pcmformat.Channel{
	{pcmformat.Mono},
	{"A", "B"},
	{pcmformat.FrontLeft, pcmformat.FrontRight},
	{}, // Sum/difference requires an additional reconstruction step.
	{pcmformat.FrontLeft, pcmformat.FrontRight},
	{pcmformat.FrontCenter, pcmformat.FrontLeft, pcmformat.FrontRight},
	{pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.BackCenter},
	{pcmformat.FrontCenter, pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.BackCenter},
	{pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.SideLeft, pcmformat.SideRight},
	{pcmformat.FrontCenter, pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.SideLeft, pcmformat.SideRight},
}

// readCoreCoding reads the primary Core coding header (Tables 5-1
// and 5-21) and returns a cursor positioned at the first subframe.
func readCoreCoding(f Frame) (bitReader, coreCoding, error) {
	r := bitsIn(f.Core)
	if f.coreXCh != 0 {
		r.end = f.coreXCh * 8
	}
	r.skip(32)
	normal := r.flag()
	r.skip(5) // SHORT was validated by parseCore.
	crc := r.flag()
	r.skip(7 + 14) // NBLKS and FSIZE.
	mode := r.read(6)
	r.skip(4) // SFREQ.
	rate := r.read(5)
	fixed := r.flag()
	drc := r.flag()
	timestamp := r.flag()
	aux := r.flag()
	r.skip(1 + 3) // HDCD, EXT_AUDIO_ID.
	extension := r.flag()
	syncEveryBlock := r.flag()
	lfe := r.read(2)
	keepPrediction := r.flag()
	if crc {
		r.skip(16)
	}
	perfect := r.flag()
	version := r.read(4)
	r.skip(2 + 3) // CHIST and PCMR.
	sum := r.read(2)
	r.skip(4) // DIALNORM; decode the stream's unadjusted PCM.
	if r.err != nil {
		return r, coreCoding{}, r.err
	}
	if fixed {
		return r, coreCoding{}, fmt.Errorf("%w: nonzero Core fixed bit", ErrInvalid)
	}
	if !normal || mode >= uint32(len(corePrimaryOrder)) || mode == 3 || rate == 31 || drc || extension && f.coreXCh == 0 || version > 7 || sum != 0 || crc {
		return r, coreCoding{}, fmt.Errorf("%w: unsupported DTS Core frame profile", ErrUnsupported)
	}
	if lfe != 0 && lfe != 2 {
		return r, coreCoding{}, fmt.Errorf("%w: DTS Core LFE interpolation mode %d", ErrUnsupported, lfe)
	}
	coding := coreCoding{
		subframes:      int(r.read(4)) + 1,
		syncEveryBlock: syncEveryBlock,
		perfect:        perfect,
		keepPrediction: keepPrediction,
		timestamp:      timestamp,
		auxiliary:      aux,
		channels:       int(r.read(3)) + 1,
		lfe:            lfe != 0,
	}
	if r.err != nil {
		return r, coreCoding{}, r.err
	}
	want := len(f.Fmt.Layout)
	if f.coreXCh != 0 {
		want--
	}
	order := corePrimaryOrder[mode]
	if coding.lfe {
		want--
		coding.lfePlane = slices.Index(f.Fmt.Layout, pcmformat.LFE)
		if coding.lfePlane < 0 {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core layout omits LFE", ErrInvalid)
		}
		if mode == 0 {
			order[0] = pcmformat.FrontCenter
		}
	}
	if coding.channels != want || coding.channels > maxCorePrimary {
		return r, coreCoding{}, fmt.Errorf("%w: DTS Core primary channel count %d, want %d", ErrInvalid, coding.channels, want)
	}
	channels := coding.channel[:coding.channels]
	for ch, speaker := range order[:coding.channels] {
		coding.planes[ch] = slices.Index(f.Fmt.Layout, speaker)
		if coding.planes[ch] < 0 {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core layout omits %s", ErrInvalid, speaker)
		}
	}
	if err := readCoreChannelCoding(&r, channels); err != nil {
		return r, coreCoding{}, err
	}
	if f.coreXCh != 0 {
		if err := coding.readXChHeader(f); err != nil {
			return r, coreCoding{}, err
		}
	}
	return r, coding, nil
}

// Tables 5-21 and 6-18 use the same coding fields for primary and XCh
// channels after their respective channel counts.
func readCoreChannelCoding(r *bitReader, channels []coreChannelCoding) error {
	for i := range channels {
		channels[i].bands = int(r.read(5)) + 2
		if channels[i].bands > coreSubbands {
			return fmt.Errorf("%w: DTS Core subband count %d", ErrInvalid, channels[i].bands)
		}
	}
	for i := range channels {
		channels[i].scalarBands = min(int(r.read(5))+1, channels[i].bands)
	}
	if r.read(3*len(channels)) != 0 {
		return fmt.Errorf("%w: DTS Core joint coding", ErrUnsupported)
	}
	for i := range channels {
		channels[i].transientBook = r.read(2)
	}
	for i := range channels {
		channels[i].scaleBook = r.read(3)
		if r.err != nil {
			return r.err
		}
		if channels[i].scaleBook == 7 {
			return fmt.Errorf("%w: reserved DTS Core scale codebook", ErrInvalid)
		}
	}
	for i := range channels {
		allocationBook := r.read(3)
		if r.err != nil {
			return r.err
		}
		if allocationBook == 7 {
			return fmt.Errorf("%w: reserved DTS Core allocation codebook", ErrInvalid)
		}
		channels[i].allocationBook = allocationBook
	}

	// For the ten allocation classes that can select a book, a Huffman
	// selector has an adjustment index after the selector array (Table 5-27).
	for i, width := range coreQuantSelectorWidths {
		for ch := range channels {
			selector := r.read(width)
			if selector < uint32(len(coreSampleTrees[i])) {
				channels[ch].sampleBooks[i] = coreSampleTrees[i][selector]
			}
		}
	}
	for i := range coreQuantSelectorWidths {
		for ch := range channels {
			if channels[ch].sampleBooks[i] != nil {
				channels[ch].adjustment[i] = coreScaleAdjustment[r.read(2)]
			}
		}
	}
	return r.err
}

var coreQuantSelectorWidths = [...]int{1, 2, 2, 2, 2, 3, 3, 3, 3, 3}

var coreScaleAdjustment = [...]float64{1, 1.125, 1.25, 1.4375} // Table 5-27.

// ETSI TS 102 114, Annex C.2.1 and Annex D.6, define four signed
// quantization indices packed as digits, with the first sample least significant.
var coreBlockCodes = [...]struct{ levels, bits int }{
	{3, 7}, {5, 10}, {7, 12}, {9, 13}, {13, 15}, {17, 17}, {25, 19},
}

type coreChannelScalars struct {
	allocation [coreSubbands]int
	prediction [coreSubbands][4]int16
	scales     [coreSubbands]float64
	transition [coreSubbands]int
	afterScale [coreSubbands]float64
}

// Tables A4 through D4 (ETSI Annex D.5.2) have at most three bits.
// The leading one preserves code length, including for codes with leading zeros.
var coreTransientCodes = [4][4]uint32{
	{0b10, 0b110, 0b1110, 0b1111},
	{0b110, 0b1110, 0b1111, 0b10},
	{0b1110, 0b1111, 0b10, 0b110},
	{0b100, 0b101, 0b110, 0b111},
}

func readCoreTransition(r *bitReader, book uint32) int {
	code := uint32(1)
	for range 3 {
		code = code<<1 | r.read(1)
		if mode := slices.Index(coreTransientCodes[book][:], code); mode >= 0 {
			return mode
		}
	}
	return 0 // Each table spans all three-bit prefixes.
}

func readCoreSubframe(r *bitReader, channels []coreChannelCoding, groups int, fixed bool) ([maxCorePrimary]coreChannelScalars, error) {
	var result [maxCorePrimary]coreChannelScalars
	var predictionMask [maxCorePrimary]uint32
	for ch, channel := range channels {
		predictionMask[ch] = r.read(channel.bands)
	}
	for ch, channel := range channels {
		for band := range channel.bands {
			if predictionMask[ch]&(1<<(channel.bands-band-1)) != 0 {
				result[ch].prediction[band] = corePredictionTaps(int(r.read(12)))
			}
		}
	}
	for ch, channel := range channels {
		for i := range channel.scalarBands {
			index, err := readCoreAllocation(r, channel.allocationBook)
			if err != nil {
				return result, err
			}
			if index >= len(coreLossyStep) {
				return result, fmt.Errorf("%w: DTS Core allocation index %d", ErrInvalid, index)
			}
			result[ch].allocation[i] = index
		}
	}
	if groups > 1 {
		for ch, channel := range channels {
			for band, index := range result[ch].allocation[:channel.scalarBands] {
				if index == 0 {
					continue
				}
				mode := readCoreTransition(r, channel.transientBook)
				if mode >= groups {
					return result, fmt.Errorf("%w: DTS Core transient outside subframe", ErrInvalid)
				}
				result[ch].transition[band] = mode
			}
		}
	}
	for ch, channel := range channels {
		previousScale := 0
		for band, index := range result[ch].allocation[:channel.scalarBands] {
			if index == 0 {
				continue
			}
			scale, err := readCoreScale(r, channel.scaleBook, &previousScale)
			if err != nil {
				return result, err
			}
			result[ch].scales[band] = coreBandScale(channel, index, scale, fixed)
			if result[ch].transition[band] != 0 {
				afterScale, err := readCoreScale(r, channel.scaleBook, &previousScale)
				if err != nil {
					return result, err
				}
				result[ch].afterScale[band] = coreBandScale(channel, index, afterScale, fixed)
			}
		}
		for band := channel.scalarBands; band < channel.bands; band++ {
			scale, err := readCoreScale(r, channel.scaleBook, &previousScale)
			if err != nil {
				return result, err
			}
			if fixed {
				result[ch].scales[band] = float64(scale)
			} else {
				result[ch].scales[band] = float64(scale) / 16
			}
		}
	}
	return result, r.err
}

type coreScalars struct {
	primary [maxCoreCoded][][coreSubbands]float64
	samples [][coreSubbands]float64
	lfe     [maxCoreBlocks * coreSubbands / lfeInterpolation]float64
}

func parseCoreScalars(r bitReader, coding coreCoding, frames int, output *coreScalars, history *corePredictorHistory, fixed bool) error {
	blockCount := frames / coreSubbands
	codedChannels := coding.codedChannels()
	length := codedChannels * blockCount
	output.samples = slices.Grow(output.samples[:0], length)[:length]
	clear(output.samples)
	for ch := range codedChannels {
		start := ch * blockCount
		output.primary[ch] = output.samples[start : start+blockCount]
	}
	blocks := 0
	for range coding.subframes {
		// Core subframe side information (Table 5-28).
		groups := int(r.read(2)) + 1
		partial := r.read(3)
		if r.err != nil {
			return r.err
		}
		if partial != 0 || blocks+8*groups > frames/coreSubbands || blocks+8*groups > maxCoreBlocks {
			return fmt.Errorf("%w: DTS Core subframe sample count", ErrInvalid)
		}
		if err := coding.decodeSubframe(&r, output, history, 0, blocks, groups, fixed); err != nil {
			return err
		}
		if coding.xch.data != nil {
			if err := coding.decodeSubframe(&coding.xch, output, history, coding.channels, blocks, groups, fixed); err != nil {
				return fmt.Errorf("DTS Core XCh: %w", err)
			}
		}
		blocks += 8 * groups
	}
	if blocks*coreSubbands != frames {
		return fmt.Errorf("%w: Core frame sample count mismatch", ErrInvalid)
	}
	// Table 5-30 places synchronization metadata after the audio arrays.
	// The PCM path uses the original channels and skips auxiliary downmix data.
	if coding.timestamp {
		r.skip(32)
	}
	if coding.auxiliary {
		size := int(r.read(6))
		if r.err != nil {
			return r.err
		}
		if size == 0 {
			return fmt.Errorf("%w: empty DTS Core auxiliary data", ErrInvalid)
		}
		r.skip((-r.pos & 31) + size*8)
	}
	return r.err
}

// The Core and XCh carry the same subframe sample arrays (Tables 5-29 and
// 6-20). The XCh group count and synchronization cadence come from Core;
// only the primary channel group carries the separate LFE samples.
func (coding *coreCoding) decodeSubframe(r *bitReader, output *coreScalars, history *corePredictorHistory, channelStart, firstBlock, groups int, fixed bool) error {
	channelEnd := coding.channels
	if channelStart != 0 {
		channelEnd++
	}
	channels := coding.channel[channelStart:channelEnd]
	primary := output.primary[channelStart:channelEnd]
	scalars, err := readCoreSubframe(r, channels, groups, fixed)
	if err != nil {
		return err
	}
	blocks := firstBlock
	for ch, channel := range channels {
		for band := channel.scalarBands; band < channel.bands; band++ {
			vector := int(r.read(10)) * 32
			scale := scalars[ch].scales[band]
			for i := range 8 * groups {
				value := float64(int8(coreHFVectors[vector+i])) * scale
				if fixed {
					value = float64((int64(value) + 8) >> 4)
				}
				primary[ch][blocks+i][band] = value
			}
		}
	}
	if coding.lfe && channelStart == 0 {
		start := blocks * coreSubbands / lfeInterpolation
		end := (blocks + 8*groups) * coreSubbands / lfeInterpolation
		if fixed {
			if err := readCoreLFEFixed(r, output.lfe[start:end]); err != nil {
				return err
			}
		} else if err := readCoreLFE(r, output.lfe[start:end]); err != nil {
			return err
		}
	}

	// Core audio arrays (Table 5-29), followed by the DSYNC word.
	for group := range groups {
		for ch, channel := range channels {
			for band, index := range scalars[ch].allocation[:channel.scalarBands] {
				if index == 0 {
					continue
				}
				scale := scalars[ch].scales[band]
				if transition := scalars[ch].transition[band]; transition != 0 && group >= transition {
					scale = scalars[ch].afterScale[band]
				}
				if index <= len(channel.sampleBooks) && channel.sampleBooks[index-1] != nil {
					tree := channel.sampleBooks[index-1]
					midpoint := len(tree) / 2
					for sample := range 8 {
						leaf := readCoreHuffmanLeaf(r, tree)
						if r.err != nil {
							return r.err
						}
						if leaf == 0 {
							return fmt.Errorf("%w: DTS Core sample codeword", ErrInvalid)
						}
						quantum := -int(leaf) - 1 - midpoint
						primary[ch][blocks+sample][band] = coreScalar(quantum, scale, fixed)
					}
					continue
				}
				if index <= len(coreBlockCodes) {
					book := coreBlockCodes[index-1]
					for half := range 2 {
						code := int(r.read(book.bits))
						for sample := range 4 {
							quantum := code%book.levels - book.levels/2
							primary[ch][blocks+half*4+sample][band] = coreScalar(quantum, scale, fixed)
							code /= book.levels
						}
						if code != 0 {
							return fmt.Errorf("%w: DTS Core block code out of range", ErrInvalid)
						}
					}
					continue
				}
				width := index - 3
				for sample := range 8 {
					raw := r.read(width)
					signed := int32(raw) << (32 - width) >> (32 - width)
					primary[ch][blocks+sample][band] = coreScalar(int(signed), scale, fixed)
				}
			}
		}
		blocks += 8
		if coding.syncEveryBlock || group == groups-1 {
			marker := r.read(16)
			if r.err != nil {
				return r.err
			}
			if marker != 0xffff {
				return fmt.Errorf("%w: missing DTS Core DSYNC", ErrInvalid)
			}
		}
	}
	for ch, channel := range channels {
		if fixed {
			restoreCoreADPCMFixed(&history[channelStart+ch], primary[ch][firstBlock:blocks], &scalars[ch].prediction, channel.bands)
		} else {
			history[channelStart+ch].restore(primary[ch][firstBlock:blocks], &scalars[ch].prediction, channel.bands)
		}
	}
	return r.err
}

func (d *coreDecoder) decode(f Frame) (codecpcm.Block, error) {
	r, coding, err := readCoreCoding(f)
	if err != nil {
		return codecpcm.Block{}, err
	}
	scalars := &d.scalars
	history := d.predictor
	if !coding.keepPrediction {
		history = corePredictorHistory{}
	}
	if err := parseCoreScalars(r, coding, f.Samples, scalars, &history, false); err != nil {
		return codecpcm.Block{}, err
	}
	d.predictor = history
	channels := len(f.Fmt.Layout)
	size := channels * f.Samples
	d.samples = slices.Grow(d.samples[:0], size)[:size]
	planes := codecpcm.Planes(d.planes[:channels], d.samples, f.Samples, f.Samples)
	fir := &coreNonPerfectFIR
	if coding.perfect {
		fir = &corePerfectFIR
	}
	for ch, index := range coding.planes[:coding.codedChannels()] {
		plane := planes[index]
		for i := range f.Samples / coreSubbands {
			offset := i * coreSubbands
			d.qmf[ch].synthesize(&scalars.primary[ch][i], plane[offset:offset+coreSubbands], fir)
		}
	}
	if coding.lfe {
		plane := planes[coding.lfePlane]
		d.lfe.synthesize(scalars.lfe[:f.Samples/lfeInterpolation], plane)
	}
	if coding.xch.data != nil {
		restoreCoreXChFloat(f.Fmt.Layout, planes)
	}
	return codecpcm.Block{Float32: planes}, nil
}

func coreOutputFormat(f Frame) pcmformat.Format {
	format := f.Fmt
	format.Encoding = pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32}
	return format
}
