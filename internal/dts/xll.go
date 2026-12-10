package dts

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// Table 8-5 and table 7-9 use the same sample-rate codes.
var xllSampleRates = [16]int{
	8000, 16000, 32000, 64000, 128000, 22050, 44100, 88200,
	176400, 352800, 12000, 24000, 48000, 96000, 192000, 384000,
}

type losslessSet struct {
	channels     int
	hierarchical bool
	residual     uint32
	mask         uint32
	pcmBits      int
	storage      int
	downmix      xllDownmix
	band         bitReader
}

type losslessPlan struct {
	sets              [maxMappedAssetChannels]losslessSet
	precision         xllPrecision
	channelMask       uint32
	samplesPerSegment int
	sizeWidth         int
	navigation        []byte
	segmentBytes      []byte
	bandCRC           uint32
	scalable          bool
	fixedLSBWidth     int
	downmix           xllDownmixPlan
}

func parseLossless(data []byte, asset assetDescriptor, headersOnly bool) (Frame, error) {
	if len(data) < 4 || binary.BigEndian.Uint32(data) != losslessSync {
		return Frame{}, fmt.Errorf("%w: missing XLL sync at ExSS offset", ErrInvalid)
	}
	// Table 8-1. Header size is in bytes including sync and CRC.
	r := bitsIn(data[:min(len(data), 6)])
	r.Skip(32)
	version := r.Read(4) + 1
	head := int(r.Read(8)) + 1
	if r.Err != nil || head < 8 || head >= len(data) {
		return Frame{}, fmt.Errorf("%w: XLL common header extent", ErrInvalid)
	}
	if !checkCRC(data[4:head]) {
		return Frame{}, fmt.Errorf("%w: XLL common header CRC", ErrInvalid)
	}
	if version != 1 || asset.rate > 96000 {
		return Frame{}, fmt.Errorf("%w: XLL version or multiple frequency bands", ErrUnsupported)
	}
	r.Data, r.End = data, (head-2)*8
	size := uint64(r.Read(int(r.Read(5))+1)) + 1
	setCount := int(r.Read(4)) + 1
	segments := 1 << r.Read(4)
	samplesPerSegment := 1 << r.Read(4)
	sizeWidth := int(r.Read(5)) + 1
	bandCRC := r.Read(2)
	scalable := r.Flag()
	maskWidth := int(r.Read(5)) + 1
	fixedLSBWidth := 0
	if scalable {
		fixedLSBWidth = int(r.Read(4))
	}
	if r.Err != nil || size <= uint64(head) {
		return Frame{}, fmt.Errorf("%w: XLL common header", ErrInvalid)
	}
	if size > uint64(len(data)) {
		if !headersOnly {
			return Frame{}, fmt.Errorf("%w: incomplete XLL frame", ErrInvalid)
		}
	} else {
		data = data[:int(size):int(size)]
	}
	maxSegmentSamples := 256
	if asset.rate > 48000 {
		maxSegmentSamples = 512
	}
	// ExSS carries up to 4096 reference-clock ticks per frame. The
	// lowest reference clock is 32 kHz and this parser handles <=96 kHz.
	if samplesPerSegment > maxSegmentSamples || segments*samplesPerSegment > 4096*3 || setCount > asset.channels {
		return Frame{}, fmt.Errorf("%w: impossible XLL segment or channel count", ErrInvalid)
	}
	gotMask := uint32(0)
	dependent := false
	totalChannels, lowerHierChannels := 0, 0
	precision := xllPrecision{
		assetBits: asset.depth,
		setCount:  setCount,
	}
	pos := head
	var sets [maxMappedAssetChannels]losslessSet
	for index := range setCount {
		set, n, err := parseLosslessSet(data[pos:], asset, maskWidth, lowerHierChannels)
		if set.pcmBits != 0 {
			precision.sets[index] = XLLChannelSetPrecision{
				Channels:    set.channels,
				PCMBits:     set.pcmBits,
				StorageBits: set.storage,
			}
			precision.parsed++
		}
		if err != nil {
			return Frame{}, precision.wrap(err)
		}
		if set.mask&gotMask != 0 || totalChannels+set.channels > asset.channels {
			return Frame{}, precision.wrap(fmt.Errorf("%w: overlapping or excess XLL channels", ErrInvalid))
		}
		pos += n
		gotMask |= set.mask
		totalChannels += set.channels
		dependent = dependent || set.residual != 0
		if set.hierarchical {
			lowerHierChannels += set.channels
		}
		sets[index] = set
	}
	if totalChannels != asset.channels {
		return Frame{}, precision.wrap(fmt.Errorf("%w: ExSS and XLL channel counts disagree", ErrInvalid))
	}
	layout, err := layoutFromMask(gotMask)
	if err != nil {
		return Frame{}, precision.wrap(err)
	}
	frame := Frame{
		Fmt:           pcmFormat(asset.rate, asset.depth, layout),
		Samples:       segments * samplesPerSegment,
		XLL:           data,
		CoreDependent: dependent,
		lossless: losslessPlan{
			sets:              sets,
			precision:         precision,
			channelMask:       gotMask,
			samplesPerSegment: samplesPerSegment,
			sizeWidth:         sizeWidth,
			bandCRC:           bandCRC,
			scalable:          scalable,
			fixedLSBWidth:     fixedLSBWidth,
		},
	}
	if !headersOnly {
		navigationSize, payloadEnd, err := checkNavigation(data[pos:], segments, setCount, sizeWidth, len(data)%4 == 0)
		if err != nil {
			return Frame{}, precision.wrap(err)
		}
		frame.lossless.navigation = data[pos : pos+navigationSize-2]
		frame.lossless.segmentBytes = data[pos+navigationSize : pos+payloadEnd]
	}
	return frame, nil
}

func parseLosslessSet(data []byte, asset assetDescriptor, maskWidth, lowerHierChannels int) (losslessSet, int, error) {
	// Table 8-4. Test the checksum before trusting a channel-set header.
	r := bitsIn(data[:min(len(data), 2)])
	size := int(r.Read(10)) + 1
	if r.Err != nil || size < 4 || size > len(data) {
		return losslessSet{}, 0, fmt.Errorf("%w: XLL channel-set header extent", ErrInvalid)
	}
	if !checkCRC(data[:size]) {
		return losslessSet{}, 0, fmt.Errorf("%w: XLL channel-set header CRC", ErrInvalid)
	}
	r.Data, r.End = data, (size-2)*8
	channels := int(r.Read(4)) + 1
	independent := r.Read(channels)
	depth, storage := int(r.Read(5))+1, int(r.Read(5))+1
	if r.Err != nil {
		return losslessSet{}, 0, fmt.Errorf("%w: incomplete XLL channel-set precision", ErrInvalid)
	}
	set := losslessSet{
		channels: channels,
		pcmBits:  depth,
		storage:  storage,
	}
	if depth > storage || depth > asset.depth {
		return set, 0, fmt.Errorf("%w: XLL channel-set PCM depth exceeds storage or ExSS maximum", ErrInvalid)
	}
	rate := xllSampleRates[r.Read(4)]
	interpolation := r.Read(2)
	replacement := r.Read(2)
	if r.Err != nil {
		return set, 0, fmt.Errorf("%w: incomplete XLL channel-set rate or replacement", ErrInvalid)
	}
	if rate != asset.rate || interpolation != 0 || replacement != 0 {
		return set, 0, fmt.Errorf("%w: XLL channel-set rate or replacement", ErrUnsupported)
	}
	primary := r.Flag()
	downmix := r.Flag()
	var downmixType uint32
	if downmix {
		set.downmix.applied = r.Flag()
		if primary {
			downmixType = r.Read(3)
		}
	}
	hierarchical := r.Flag()
	if downmix {
		set.downmix.matrix = r
		set.downmix.primary = primary
		coefficients := (channels + 1) * lowerHierChannels
		if primary {
			// Table 8-8, number of output channels for each downmix type.
			outputs := [...]int{1, 2, 2, 3, 3, 4, 4, 0}[downmixType]
			if outputs == 0 {
				return set, 0, fmt.Errorf("%w: reserved XLL downmix type", ErrInvalid)
			}
			coefficients = channels * outputs
		}
		r.Skip(9 * coefficients)
	}
	masked := r.Flag()
	mask := r.Read(maskWidth)
	if r.Err != nil {
		return set, 0, fmt.Errorf("%w: incomplete XLL channel-set metadata", ErrInvalid)
	}
	if !masked {
		return set, 0, fmt.Errorf("%w: XLL angular speaker positions", ErrUnsupported)
	}
	if bits.OnesCount32(mask) != channels {
		return set, 0, fmt.Errorf("%w: inconsistent XLL speaker mask %#x", ErrInvalid, mask)
	}
	// A zero bit marks channels whose residual must be added to lossy PCM.
	set.residual = ((1 << channels) - 1) &^ independent
	set.hierarchical, set.mask, set.band = hierarchical, mask, r
	return set, size, nil
}

func checkNavigation(data []byte, segments, sets, width int, frameAligned bool) (header, payloadEnd int, err error) {
	// Figure 8-4 and clause 8.4.3 store one size per segment and channel
	// set in a single band. Per-segment totals are derived from those sizes.
	bits := segments * sets * width
	head := (bits+7)/8 + 2
	if head > len(data) || !checkCRC(data[:head]) {
		return 0, 0, fmt.Errorf("%w: XLL NAVI extent or CRC", ErrInvalid)
	}
	r := bitsIn(data[:head-2])
	left := len(data) - head
	for range segments * sets {
		size := uint64(r.Read(width)) + 1
		if size > uint64(left) {
			return 0, 0, fmt.Errorf("%w: XLL NAVI segment exceeds frame", ErrInvalid)
		}
		left -= int(size)
	}
	end := len(data) - left
	if r.Read((8-bits%8)%8) != 0 || !validXLLTail(data[end:], frameAligned) {
		return 0, 0, fmt.Errorf("%w: XLL NAVI or frame padding", ErrInvalid)
	}
	return head, end, nil
}

// DTS:X carriers can append an extension inside the length declared by the
// XLL common header. The checked NAVI sizes bound the compatible bed.
func validXLLTail(tail []byte, frameAligned bool) bool {
	if len(tail) <= 3 {
		// Some encoders write nonzero values in the bytes needed to
		// align the end of the declared frame to a 32-bit boundary.
		return frameAligned || zeroPadding(tail)
	}
	for range 3 {
		if tail[0] != 0 {
			break
		}
		tail = tail[1:]
	}
	const dtsXSync = 0x02000850
	return len(tail) >= 4 && binary.BigEndian.Uint32(tail) == dtsXSync
}

func zeroPadding(data []byte) bool {
	if len(data) > 3 {
		return false
	}
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}
