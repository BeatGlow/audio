package dts

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	// Table 7-15 assigns the first four bits to the backward-compatible
	// substream and the next six to components stored in ExSS.
	extCore = 0x010
	extXBR  = 0x020
	extXXCH = 0x040
	extX96  = 0x080
	extLBR  = 0x100
	extXLL  = 0x200
)

type assetDescriptor struct {
	channels int
	depth    int
	rate     int
	coreSize int
	xllStart int
	xllSize  int
}

func parseExtension(data, core []byte) (Frame, int, error) {
	// Table 7-2. The size fields can be read from the first ten bytes.
	r := bitsIn(data[:min(len(data), 10)])
	r.skip(40)
	index := r.read(2)
	hdrWidth, sizeWidth := 8, 16
	if r.flag() {
		hdrWidth, sizeWidth = 12, 20
	}
	head := int(r.read(hdrWidth)) + 1
	size := int(r.read(sizeWidth)) + 1
	if r.err != nil {
		return Frame{}, 0, r.err
	}
	if head < 10 || head >= size {
		return Frame{}, 0, fmt.Errorf("%w: ExSS size", ErrInvalid)
	}
	if size > len(data) {
		return Frame{}, 0, io.ErrUnexpectedEOF
	}
	if !checkCRC(data[5:head]) {
		return Frame{}, 0, fmt.Errorf("%w: ExSS header CRC", ErrInvalid)
	}
	r.data, r.end = data, (head-2)*8
	if index != 0 || !r.flag() {
		return Frame{}, 0, fmt.Errorf("%w: ExSS requires substream zero and static metadata", ErrUnsupported)
	}

	clock := [...]int{32000, 44100, 48000, 0}[r.read(2)]
	ticks := 512 * (int(r.read(3)) + 1)
	if r.flag() {
		r.skip(36)
	}
	presentations, assets := r.read(3)+1, r.read(3)+1
	if clock == 0 || r.err != nil {
		return Frame{}, 0, fmt.Errorf("%w: ExSS reference clock", ErrInvalid)
	}
	if presentations != 1 || assets != 1 {
		return Frame{}, 0, fmt.Errorf("%w: multiple ExSS presentations or assets", ErrUnsupported)
	}
	active := r.read(1)
	assetMask := uint32(0)
	if active != 0 {
		assetMask = r.read(8)
	}
	mixing := r.flag()
	assetSize := int(r.read(sizeWidth)) + 1
	if r.err != nil || assetSize != size-head {
		return Frame{}, 0, fmt.Errorf("%w: ExSS asset extent", ErrInvalid)
	}
	if assetMask != 1 || mixing {
		return Frame{}, 0, fmt.Errorf("%w: ExSS inactive asset or mixing metadata", ErrUnsupported)
	}
	asset, err := parseAsset(&r, sizeWidth)
	if err != nil {
		return Frame{}, 0, err
	}
	if asset.xllStart > assetSize || asset.xllSize > assetSize-asset.xllStart {
		return Frame{}, 0, fmt.Errorf("%w: XLL exceeds ExSS asset", ErrInvalid)
	}
	if asset.coreSize != 0 {
		if core != nil {
			return Frame{}, 0, fmt.Errorf("%w: multiple Core components", ErrUnsupported)
		}
		payload := data[head : head+asset.coreSize : head+asset.coreSize]
		if len(payload) < 4 || binary.BigEndian.Uint32(payload) != extensionCoreSync {
			return Frame{}, 0, fmt.Errorf("%w: ExSS Core sync", ErrInvalid)
		}
		nested, n, err := parseCore(payload)
		if err != nil {
			return Frame{}, 0, err
		}
		if n != asset.coreSize {
			return Frame{}, 0, fmt.Errorf("%w: ExSS Core size differs from Core header", ErrInvalid)
		}
		core = nested.Core
	}
	from, to := head+asset.xllStart, head+asset.xllStart+asset.xllSize
	frame, err := parseLossless(data[from:to:to], asset)
	if err != nil {
		return Frame{}, 0, err
	}
	if frame.CoreDependent && core == nil {
		return Frame{}, 0, fmt.Errorf("%w: XLL residual without Core audio", ErrInvalid)
	}
	if frame.Samples*clock != ticks*frame.Fmt.RateHz {
		return Frame{}, 0, fmt.Errorf("%w: ExSS and XLL durations disagree", ErrInvalid)
	}
	frame.Core = core
	return frame, size, nil
}

// Tables 7-5 through 7-7. The descriptor has a byte length measured from
// its first bit, which need not be byte-aligned in the ExSS header.
func parseAsset(h *bitReader, sizeWidth int) (assetDescriptor, error) {
	r := *h
	start := r.pos
	size := int(r.read(9)) + 1
	if r.err != nil || start+size*8 > r.end || start+size*8 < r.pos {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS descriptor size", ErrInvalid)
	}
	r.end = start + size*8
	h.pos = r.end
	if r.read(3) != 0 {
		return assetDescriptor{}, fmt.Errorf("%w: single ExSS asset has nonzero index", ErrInvalid)
	}

	if r.flag() {
		r.skip(4)
	}
	if r.flag() {
		r.skip(24)
	}
	if r.flag() {
		r.skip((int(r.read(10)) + 1) * 8)
	}
	var asset assetDescriptor
	asset.depth = int(r.read(5)) + 1
	asset.rate = xllSampleRates[r.read(4)]
	asset.channels = int(r.read(8)) + 1
	oneToOne := r.flag()
	if r.err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS asset metadata", ErrInvalid)
	}
	if asset.channels > maxMappedAssetChannels || !oneToOne {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS channel mapping", ErrUnsupported)
	}
	stereo := asset.channels > 2 && r.flag()
	if asset.channels > 6 {
		r.skip(1) // Embedded six-channel downmix.
	}
	if r.flag() {
		r.skip((int(r.read(2)) + 1) * 4)
	}
	remaps := r.read(3)
	if r.err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS speaker metadata", ErrInvalid)
	}
	if remaps != 0 {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS speaker remaps", ErrUnsupported)
	}
	drc := r.flag()
	if drc {
		r.skip(8)
	}
	if r.flag() {
		r.skip(5)
	}
	if drc && stereo {
		r.skip(8)
	}
	mode := r.read(2)
	mask := uint32(extXLL)
	if mode == 0 {
		mask = r.read(12)
	}
	if r.err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS navigation metadata", ErrInvalid)
	}
	if mode > 1 || mask&extXLL == 0 {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS asset without XLL", ErrUnsupported)
	}
	if mask&extCore != 0 {
		asset.coreSize = int(r.read(14)) + 1
		asset.xllStart = asset.coreSize
		if !r.flag() {
			return assetDescriptor{}, fmt.Errorf("%w: ExSS Core requires a prior packet", ErrUnsupported)
		}
		r.skip(2)
	}
	for _, component := range []uint32{extXBR, extXXCH, extX96, extLBR} {
		if mask&component == 0 {
			continue
		}
		width := 14
		if component == extX96 {
			width = 12
		}
		asset.xllStart += int(r.read(width)) + 1
		if component == extLBR && r.flag() {
			r.skip(2)
		}
	}
	asset.xllSize = int(r.read(sizeWidth)) + 1
	sync := r.flag()
	if r.err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS XLL navigation", ErrInvalid)
	}
	if !sync {
		return assetDescriptor{}, fmt.Errorf("%w: XLL requires a prior packet", ErrUnsupported)
	}
	r.skip(4) // Peak bitrate smoothing buffer size.
	delay := r.read(int(r.read(5)) + 1)
	offset := r.read(sizeWidth)
	if mask&0x400 != 0 {
		r.skip(16)
	}
	if mask&0x800 != 0 {
		r.skip(16)
	}
	r.skip(3) // DTS-HD stream ID.
	if r.err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS XLL navigation", ErrInvalid)
	}
	if delay != 0 || offset != 0 {
		return assetDescriptor{}, fmt.Errorf("%w: XLL buffering across packets", ErrUnsupported)
	}
	return asset, nil
}
