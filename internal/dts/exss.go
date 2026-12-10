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
	samples  int
	syncAt   int
	delay    uint32
}

func parseExtension(data, core []byte) (Frame, int, error) {
	// Table 7-2. The size fields can be read from the first ten bytes.
	r := bitsIn(data[:min(len(data), 10)])
	r.Skip(40)
	index := r.Read(2)
	hdrWidth, sizeWidth := 8, 16
	if r.Flag() {
		hdrWidth, sizeWidth = 12, 20
	}
	head := int(r.Read(hdrWidth)) + 1
	size := int(r.Read(sizeWidth)) + 1
	if r.Err != nil {
		return Frame{}, 0, r.Err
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
	r.Data, r.End = data, (head-2)*8
	if index != 0 || !r.Flag() {
		return Frame{}, 0, fmt.Errorf("%w: ExSS requires substream zero and static metadata", ErrUnsupported)
	}

	clock := [...]int{32000, 44100, 48000, 0}[r.Read(2)]
	ticks := 512 * (int(r.Read(3)) + 1)
	if r.Flag() {
		r.Skip(36)
	}
	presentations, assets := r.Read(3)+1, r.Read(3)+1
	if clock == 0 || r.Err != nil {
		return Frame{}, 0, fmt.Errorf("%w: ExSS reference clock", ErrInvalid)
	}
	if presentations != 1 || assets != 1 {
		return Frame{}, 0, fmt.Errorf("%w: multiple ExSS presentations or assets", ErrUnsupported)
	}
	active := r.Read(1)
	assetMask := uint32(0)
	if active != 0 {
		assetMask = r.Read(8)
	}
	mixing := r.Flag()
	assetSize := int(r.Read(sizeWidth)) + 1
	if r.Err != nil || assetSize != size-head {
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
	asset.samples = ticks * asset.rate / clock
	if asset.samples*clock != ticks*asset.rate {
		return Frame{}, 0, fmt.Errorf("%w: ExSS duration is not a whole PCM sample", ErrInvalid)
	}
	from, to := head+asset.xllStart, head+asset.xllStart+asset.xllSize
	return Frame{
		Core:  core,
		XLL:   data[from:to:to],
		asset: asset,
	}, size, nil
}

// Tables 7-5 through 7-7. The descriptor has a byte length measured from
// its first bit, which need not be byte-aligned in the ExSS header.
func parseAsset(h *bitReader, sizeWidth int) (assetDescriptor, error) {
	r := *h
	start := r.Pos
	size := int(r.Read(9)) + 1
	if r.Err != nil || start+size*8 > r.End || start+size*8 < r.Pos {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS descriptor size", ErrInvalid)
	}
	r.End = start + size*8
	h.Pos = r.End
	if r.Read(3) != 0 {
		return assetDescriptor{}, fmt.Errorf("%w: single ExSS asset has nonzero index", ErrInvalid)
	}

	if r.Flag() {
		r.Skip(4)
	}
	if r.Flag() {
		r.Skip(24)
	}
	if r.Flag() {
		r.Skip((int(r.Read(10)) + 1) * 8)
	}
	var asset assetDescriptor
	asset.depth = int(r.Read(5)) + 1
	asset.rate = xllSampleRates[r.Read(4)]
	asset.channels = int(r.Read(8)) + 1
	oneToOne := r.Flag()
	if r.Err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS asset metadata", ErrInvalid)
	}
	if asset.channels > maxMappedAssetChannels || !oneToOne {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS channel mapping", ErrUnsupported)
	}
	stereo := asset.channels > 2 && r.Flag()
	if asset.channels > 6 {
		r.Skip(1) // Embedded six-channel downmix.
	}
	if r.Flag() {
		r.Skip((int(r.Read(2)) + 1) * 4)
	}
	remaps := r.Read(3)
	if r.Err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS speaker metadata", ErrInvalid)
	}
	if remaps != 0 {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS speaker remaps", ErrUnsupported)
	}
	drc := r.Flag()
	if drc {
		r.Skip(8)
	}
	if r.Flag() {
		r.Skip(5)
	}
	if drc && stereo {
		r.Skip(8)
	}
	mode := r.Read(2)
	mask := uint32(extXLL)
	if mode == 0 {
		mask = r.Read(12)
	}
	if r.Err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS navigation metadata", ErrInvalid)
	}
	if mode > 1 || mask&extXLL == 0 {
		return assetDescriptor{}, fmt.Errorf("%w: ExSS asset without XLL", ErrUnsupported)
	}
	if mask&extCore != 0 {
		asset.coreSize = int(r.Read(14)) + 1
		asset.xllStart = asset.coreSize
		if !r.Flag() {
			return assetDescriptor{}, fmt.Errorf("%w: ExSS Core requires a prior packet", ErrUnsupported)
		}
		r.Skip(2)
	}
	for _, component := range []uint32{extXBR, extXXCH, extX96, extLBR} {
		if mask&component == 0 {
			continue
		}
		width := 14
		if component == extX96 {
			width = 12
		}
		asset.xllStart += int(r.Read(width)) + 1
		if component == extLBR && r.Flag() {
			r.Skip(2)
		}
	}
	asset.xllSize = int(r.Read(sizeWidth)) + 1
	asset.syncAt = -1
	if r.Flag() {
		r.Skip(4) // Peak bitrate smoothing buffer size.
		asset.delay = r.Read(int(r.Read(5)) + 1)
		asset.syncAt = int(r.Read(sizeWidth))
	}
	if mask&0x400 != 0 {
		r.Skip(16)
	}
	if mask&0x800 != 0 {
		r.Skip(16)
	}
	r.Skip(3) // DTS-HD stream ID.
	if r.Err != nil {
		return assetDescriptor{}, fmt.Errorf("%w: incomplete ExSS XLL navigation", ErrInvalid)
	}
	if asset.syncAt >= 0 && asset.syncAt > asset.xllSize-4 {
		return assetDescriptor{}, fmt.Errorf("%w: XLL sync offset exceeds the asset", ErrInvalid)
	}
	return asset, nil
}
