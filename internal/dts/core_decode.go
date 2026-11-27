package dts

import (
	"fmt"
	"slices"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	maxCoreBlocks   = 128
	maxCoreChannels = 2
)

type coreDecoder struct {
	qmf     [maxCoreChannels]coreQMF
	samples []float32
	planes  [maxCoreChannels][]float32
}

type coreCoding struct {
	subframes      int
	syncEveryBlock bool
	channels       int
	channel        [maxCoreChannels]coreChannelCoding
}

type coreChannelCoding struct {
	bands          int
	allocationBits int
	selectors      [10]uint32
}

// readCoreCoding reads the primary Core coding header (Tables 5-1
// and 5-21) and returns a cursor positioned at the first subframe.
func readCoreCoding(f Frame) (bitReader, coreCoding, error) {
	r := bitsIn(f.Core)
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
	r.skip(1) // HFLAG affects ADPCM history only.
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
	if !normal || (mode != 0 && mode != 2) || rate == 31 || drc || timestamp || aux || extension || lfe != 0 || perfect || version > 7 || sum != 0 || crc {
		return r, coreCoding{}, fmt.Errorf("%w: unsupported DTS Core frame profile", ErrUnsupported)
	}
	coding := coreCoding{
		subframes:      int(r.read(4)) + 1,
		syncEveryBlock: syncEveryBlock,
		channels:       int(r.read(3)) + 1,
	}
	if r.err != nil {
		return r, coreCoding{}, r.err
	}
	if want := 1 + int(mode)/2; coding.channels != want {
		return r, coreCoding{}, fmt.Errorf("%w: DTS Core primary channel count %d, want %d", ErrInvalid, coding.channels, want)
	}
	channels := coding.channel[:coding.channels]
	for i := range channels {
		channels[i].bands = int(r.read(5)) + 2
		if channels[i].bands > coreSubbands {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core subband count %d", ErrInvalid, channels[i].bands)
		}
	}
	for _, channel := range channels {
		vqStart := int(r.read(5)) + 1
		if r.err != nil {
			return r, coreCoding{}, r.err
		}
		if vqStart < channel.bands {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core high-frequency VQ", ErrUnsupported)
		}
	}
	joint := r.read(3 * coding.channels)
	transientBooks := r.read(2 * coding.channels)
	if joint != 0 || transientBooks != 0 {
		return r, coreCoding{}, fmt.Errorf("%w: DTS Core joint coding or transient codebook", ErrUnsupported)
	}
	for range channels {
		book := r.read(3)
		if r.err != nil {
			return r, coreCoding{}, r.err
		}
		if book != 6 {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core scale codebook", ErrUnsupported)
		}
	}
	for i := range channels {
		allocationBook := int(r.read(3))
		if r.err != nil {
			return r, coreCoding{}, r.err
		}
		if allocationBook != 5 && allocationBook != 6 {
			return r, coreCoding{}, fmt.Errorf("%w: DTS Core allocation codebook", ErrUnsupported)
		}
		channels[i].allocationBits = allocationBook - 1
	}

	// For the ten allocation classes that can select a book, a Huffman
	// selector has an adjustment index after the selector array (Table 5-27).
	selectorWidths := [...]int{1, 2, 2, 2, 2, 3, 3, 3, 3, 3}
	for i, width := range selectorWidths {
		for ch := range channels {
			channels[ch].selectors[i] = r.read(width)
		}
	}
	for i, width := range selectorWidths {
		for _, channel := range channels {
			if channel.selectors[i] != (1<<width)-1 {
				r.skip(2)
			}
		}
	}
	return r, coding, r.err
}

type coreChannelScalars struct {
	allocation [coreSubbands]int
	scales     [coreSubbands]float64
}

func readCoreSubframe(r *bitReader, channels []coreChannelCoding, groups int) ([maxCoreChannels]coreChannelScalars, error) {
	var result [maxCoreChannels]coreChannelScalars
	for _, channel := range channels {
		if r.read(channel.bands) != 0 { // PMODE, one flag per active band.
			return result, fmt.Errorf("%w: DTS Core ADPCM prediction", ErrUnsupported)
		}
	}
	for ch, channel := range channels {
		for i := range channel.bands {
			index := int(r.read(channel.allocationBits))
			if index >= len(coreLossyStep) {
				return result, fmt.Errorf("%w: DTS Core allocation index %d", ErrInvalid, index)
			}
			if index > 0 && index <= len(channel.selectors) && (index < 8 || channel.selectors[index-1] != 7) {
				return result, fmt.Errorf("%w: DTS Core entropy-coded scalar samples", ErrUnsupported)
			}
			result[ch].allocation[i] = index
		}
	}
	if groups > 1 {
		for ch, channel := range channels {
			for _, index := range result[ch].allocation[:channel.bands] {
				if index != 0 && r.flag() { // A4 codeword 0 is no transient.
					return result, fmt.Errorf("%w: DTS Core subframe transient", ErrUnsupported)
				}
			}
		}
	}
	for ch, channel := range channels {
		for band, index := range result[ch].allocation[:channel.bands] {
			if index == 0 {
				continue
			}
			scale := int(r.read(7))
			if scale >= len(coreRMS7) {
				return result, fmt.Errorf("%w: DTS Core scale factor %d", ErrInvalid, scale)
			}
			result[ch].scales[band] = float64(coreRMS7[scale]) * float64(coreLossyStep[index]) / (1 << 22)
		}
	}
	return result, r.err
}

func parseCoreScalars(f Frame, output *[maxCoreChannels][maxCoreBlocks][coreSubbands]float64) error {
	r, coding, err := readCoreCoding(f)
	if err != nil {
		return err
	}

	channels := coding.channel[:coding.channels]
	blocks := 0
	for range coding.subframes {
		// Core subframe side information (Table 5-28).
		groups := int(r.read(2)) + 1
		partial := r.read(3)
		if r.err != nil {
			return r.err
		}
		if partial != 0 || blocks+8*groups > f.Samples/coreSubbands || blocks+8*groups > maxCoreBlocks {
			return fmt.Errorf("%w: DTS Core subframe sample count", ErrInvalid)
		}
		scalars, err := readCoreSubframe(&r, channels, groups)
		if err != nil {
			return err
		}

		// Core audio arrays (Table 5-29). NFE transmits 8 two's-complement
		// scalars per allocated band, then the DSYNC word.
		for group := range groups {
			for ch, channel := range channels {
				for band, index := range scalars[ch].allocation[:channel.bands] {
					if index == 0 {
						continue
					}
					width := index - 3
					for sample := range 8 {
						raw := r.read(width)
						signed := int32(raw) << (32 - width) >> (32 - width)
						output[ch][blocks+sample][band] = float64(signed) * scalars[ch].scales[band]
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
	}
	if blocks*coreSubbands != f.Samples {
		return fmt.Errorf("%w: Core frame sample count mismatch", ErrInvalid)
	}
	return r.err
}

func (d *coreDecoder) decode(f Frame) (codecpcm.Block, error) {
	var bands [maxCoreChannels][maxCoreBlocks][coreSubbands]float64
	if err := parseCoreScalars(f, &bands); err != nil {
		return codecpcm.Block{}, err
	}
	channels := len(f.Fmt.Layout)
	size := channels * f.Samples
	d.samples = slices.Grow(d.samples[:0], size)[:size]
	planes := codecpcm.Planes(d.planes[:channels], d.samples, f.Samples, f.Samples)
	for ch, plane := range planes {
		for i := range f.Samples / coreSubbands {
			offset := i * coreSubbands
			d.qmf[ch].synthesize(&bands[ch][i], plane[offset:offset+coreSubbands])
		}
	}
	return codecpcm.Block{Float32: planes}, nil
}

func coreOutputFormat(f Frame) pcmformat.Format {
	format := f.Fmt
	format.Encoding = pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32}
	return format
}
