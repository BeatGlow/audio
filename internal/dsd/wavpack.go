package dsd

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/BeatGlow/audio"
)

const (
	wavPackHeaderBytes = 32
	wavPackMaxBlock    = 16 << 20
	wavPackDSDFlag     = uint32(0x80000000)
	wavPackMonoFlag    = uint32(4)
	wavPackFalseStereo = uint32(0x40000000)
	wavPackInitial     = uint32(0x800)
	wavPackFinal       = uint32(0x1000)
)

var errWavPackDSD = errors.New("invalid WavPack DSD block")

var wavPackRates = [...]uint32{
	6000, 8000, 9600, 11025, 12000, 16000, 22050, 24000,
	32000, 44100, 48000, 64000, 88200, 96000, 192000, 0,
}

type wavPackDSDHeader struct {
	blockSize      int
	blockIndex     uint64
	blockSamples   uint32
	totalSamples   uint64
	flags          uint32
	crc            uint32
	channels       int
	totalChannels  int
	hasChannelInfo bool
	monoData       bool
	channelMask    uint32
	rate           int
	multiplier     byte
	mode           byte
	data           []byte
}

type wavPackDSDSource struct {
	ctx      context.Context
	input    io.Reader
	format   audio.DSDFormat
	channels int
	remain   uint64
	position uint64
	data     []byte
	offset   int
	closed   bool
}

// OpenWavPackDSD opens a WavPack stream containing raw or compressed DSD.
func OpenWavPackDSD(ctx context.Context, input io.Reader) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, audio.ErrUnsupportedFormat
	}
	block, err := readWavPackDSDBlock(input)
	if err != nil {
		return nil, fmt.Errorf("read WavPack DSD header: %w", err)
	}
	group, decoded, err := readWavPackDSDGroup(input, block, 0)
	if err != nil {
		return nil, fmt.Errorf("read WavPack DSD block group: %w", err)
	}
	if block.flags&wavPackDSDFlag == 0 || block.totalSamples == 0 ||
		block.totalSamples > math.MaxInt64/8 || group.totalChannels < 1 || group.totalChannels > 32 {
		return nil, fmt.Errorf("%w: unsupported WavPack DSD geometry", audio.ErrUnsupportedFormat)
	}
	format := audio.DSDFormat{
		RateHz: block.rate, SampleCount: int64(block.totalSamples * 8),
		Layout: audio.LayoutFromMask(group.totalChannels, group.channelMask),
	}
	if _, err := wavPackDSDByteSize(format); err != nil {
		return nil, err
	}
	return &wavPackDSDSource{
		ctx: ctx, input: input, format: format, channels: group.totalChannels,
		remain: uint64(block.totalSamples) * uint64(group.totalChannels), data: decoded,
	}, nil
}

func (s *wavPackDSDSource) DSDFormat() audio.DSDFormat { return s.format }

func (s *wavPackDSDSource) Read(p []byte) (int, error) {
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if len(p) == 0 {
		return 0, nil
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	for s.offset == len(s.data) {
		if s.remain == 0 {
			return 0, io.EOF
		}
		block, decoded, err := readWavPackDSDGroup(s.input, wavPackDSDHeader{}, s.channels)
		if err != nil {
			return 0, err
		}
		if block.flags&wavPackDSDFlag == 0 || block.totalSamples != uint64(s.format.SampleCount/8) ||
			block.rate != s.format.RateHz || block.totalChannels != s.channels || block.blockSamples == 0 ||
			block.blockIndex != s.position/uint64(s.channels) {
			return 0, errWavPackDSD
		}
		s.data, s.offset = decoded, 0
	}
	remaining := uint64(len(s.data) - s.offset)
	if remaining > s.remain {
		return 0, errWavPackDSD
	}
	p = p[:min(len(p), int(min(s.remain, uint64(math.MaxInt))))]
	n := copy(p, s.data[s.offset:])
	s.offset += n
	s.remain -= uint64(n)
	s.position += uint64(n)
	return n, nil
}

func (s *wavPackDSDSource) Close() error {
	s.closed = true
	s.data = nil
	return nil
}

func wavPackDSDByteSize(format audio.DSDFormat) (int64, error) {
	channels := len(format.Layout)
	if format.RateHz <= 0 || format.SampleCount < 0 || channels < 1 || channels > 32 {
		return 0, fmt.Errorf("%w: invalid WavPack DSD format", audio.ErrUnsupportedFormat)
	}
	bytes := (format.SampleCount + 7) / 8
	if bytes > math.MaxInt64/int64(channels) {
		return 0, fmt.Errorf("%w: WavPack DSD size overflow", audio.ErrUnsupportedFormat)
	}
	return bytes * int64(channels), nil
}

func readWavPackDSDBlock(input io.Reader) (wavPackDSDHeader, error) {
	var raw [wavPackHeaderBytes]byte
	if _, err := io.ReadFull(input, raw[:]); err != nil {
		return wavPackDSDHeader{}, err
	}
	if string(raw[:4]) != "wvpk" {
		return wavPackDSDHeader{}, fmt.Errorf("%w: bad block signature %q", errWavPackDSD, raw[:4])
	}
	blockSize := uint64(binary.LittleEndian.Uint32(raw[4:])) + 8
	if blockSize < wavPackHeaderBytes || blockSize > wavPackMaxBlock {
		return wavPackDSDHeader{}, fmt.Errorf("%w: invalid block size %d", errWavPackDSD, blockSize)
	}
	block := make([]byte, int(blockSize))
	copy(block, raw[:])
	if _, err := io.ReadFull(input, block[wavPackHeaderBytes:]); err != nil {
		return wavPackDSDHeader{}, err
	}
	h := wavPackDSDHeader{
		blockSize:    len(block),
		blockIndex:   uint64(binary.LittleEndian.Uint32(raw[16:])) | uint64(raw[10])<<32,
		blockSamples: binary.LittleEndian.Uint32(raw[20:]),
		flags:        binary.LittleEndian.Uint32(raw[24:]),
		crc:          binary.LittleEndian.Uint32(raw[28:]),
	}
	total := binary.LittleEndian.Uint32(raw[12:])
	if total == math.MaxUint32 {
		return wavPackDSDHeader{}, fmt.Errorf("%w: unknown WavPack sample count", audio.ErrUnsupportedFormat)
	}
	upper := uint64(raw[11])
	h.totalSamples = uint64(total) + upper<<32 - upper
	h.channels = 2
	if h.flags&wavPackMonoFlag != 0 {
		h.channels = 1
	}
	h.totalChannels = h.channels
	h.monoData = h.flags&wavPackMonoFlag != 0 || h.flags&wavPackFalseStereo != 0
	baseRate := wavPackRates[h.flags>>23&15]
	for offset := wavPackHeaderBytes; offset < len(block); {
		id, length, dataOffset, next, err := readWavPackMetadata(block, offset)
		if err != nil {
			return wavPackDSDHeader{}, fmt.Errorf("metadata at %d: %w", offset, err)
		}
		data := block[dataOffset : dataOffset+length]
		switch id {
		case 0x0e:
			if length < 2 || data[0] > 31 || data[1] != 0 && data[1] != 1 && data[1] != 3 {
				return wavPackDSDHeader{}, fmt.Errorf("%w: invalid DSD metadata at %d (length %d, exponent/mode %x)", errWavPackDSD, offset, length, data[:min(length, 2)])
			}
			h.multiplier, h.mode, h.data = data[0], data[1], data[2:]
		case 0x0d:
			if length > 0 {
				h.totalChannels, h.channelMask, err = parseWavPackChannelInfo(data)
				if err != nil {
					return wavPackDSDHeader{}, err
				}
				h.hasChannelInfo = true
			}
		case 0x27:
			if length == 3 || length == 4 {
				baseRate = uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
				if length == 4 {
					baseRate |= uint32(data[3]&0x7f) << 24
				}
			}
		}
		offset = next
	}
	if len(h.data) == 0 || baseRate == 0 {
		return wavPackDSDHeader{}, fmt.Errorf("%w: DSD metadata missing (base rate %d, data %d bytes)", errWavPackDSD, baseRate, len(h.data))
	}
	rate := uint64(baseRate) << (h.multiplier + 3)
	if rate > math.MaxInt || !isSupportedDSDRate(int(rate)) {
		return wavPackDSDHeader{}, audio.ErrUnsupportedSampleRate
	}
	h.rate = int(rate)
	return h, nil
}

func parseWavPackChannelInfo(data []byte) (int, uint32, error) {
	if len(data) == 0 || len(data) > 7 {
		return 0, 0, fmt.Errorf("%w: invalid WavPack channel metadata", errWavPackDSD)
	}
	channels := int(data[0])
	maskOffset := 1
	maskBytes := len(data) - 1
	if len(data) >= 6 {
		channels = (int(data[0]) | int(data[2]&0x0f)<<8) + 1
		streams := (int(data[1]) | int(data[2]&0xf0)<<4) + 1
		if channels > streams*2 {
			return 0, 0, fmt.Errorf("%w: WavPack channel count %d exceeds %d streams", errWavPackDSD, channels, streams)
		}
		maskOffset = 3
		maskBytes = min(len(data)-maskOffset, 4)
	}
	if channels < 1 || channels > 32 {
		return 0, 0, fmt.Errorf("%w: unsupported WavPack channel count %d", audio.ErrUnsupportedFormat, channels)
	}
	var mask uint32
	for i, value := range data[maskOffset : maskOffset+maskBytes] {
		mask |= uint32(value) << (8 * i)
	}
	return channels, mask, nil
}

func readWavPackDSDGroup(input io.Reader, first wavPackDSDHeader, expectedChannels int) (wavPackDSDHeader, []byte, error) {
	var err error
	if first.blockSize == 0 {
		first, err = readWavPackDSDBlock(input)
		if err != nil {
			return wavPackDSDHeader{}, nil, err
		}
	}
	if first.flags&wavPackDSDFlag == 0 || first.blockSamples == 0 || first.flags&wavPackInitial == 0 {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	totalChannels := first.totalChannels
	if !first.hasChannelInfo {
		totalChannels = expectedChannels
		if totalChannels == 0 {
			totalChannels = first.channels
		}
	} else if expectedChannels != 0 && totalChannels != expectedChannels {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	if totalChannels < 1 || totalChannels > 32 {
		return wavPackDSDHeader{}, nil, fmt.Errorf("%w: unsupported WavPack channel count %d", audio.ErrUnsupportedFormat, totalChannels)
	}
	blocks := []wavPackDSDHeader{first}
	channels := first.channels
	lastFlags := first.flags
	for lastFlags&wavPackFinal == 0 {
		block, err := readWavPackDSDBlock(input)
		if err != nil {
			return wavPackDSDHeader{}, nil, err
		}
		if block.flags&wavPackDSDFlag == 0 || block.flags&wavPackInitial != 0 ||
			block.totalSamples != first.totalSamples || block.rate != first.rate ||
			block.blockIndex != first.blockIndex || block.blockSamples != first.blockSamples ||
			block.hasChannelInfo && block.totalChannels != totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		if len(blocks) >= totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		blocks = append(blocks, block)
		channels += block.channels
		if channels > totalChannels {
			return wavPackDSDHeader{}, nil, errWavPackDSD
		}
		lastFlags = block.flags
	}
	if channels != totalChannels {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	first.totalChannels = totalChannels
	if uint64(first.blockSamples)*uint64(totalChannels) > uint64(math.MaxInt) {
		return wavPackDSDHeader{}, nil, errWavPackDSD
	}
	out := make([]byte, int(first.blockSamples)*totalChannels)
	channelOffset := 0
	for _, block := range blocks {
		decoded, err := decodeWavPackDSDBlock(block)
		if err != nil {
			return wavPackDSDHeader{}, nil, fmt.Errorf("WavPack DSD mode %d: %w", block.mode, err)
		}
		for sample := 0; sample < int(first.blockSamples); sample++ {
			outOffset := sample*totalChannels + channelOffset
			dataOffset := sample * block.channels
			copy(out[outOffset:outOffset+block.channels], decoded[dataOffset:dataOffset+block.channels])
		}
		channelOffset += block.channels
	}
	return first, out, nil
}

func readWavPackMetadata(block []byte, offset int) (id byte, length, dataOffset, next int, err error) {
	if offset < wavPackHeaderBytes || len(block)-offset < 2 {
		return 0, 0, 0, 0, errWavPackDSD
	}
	id = block[offset]
	length = int(block[offset+1]) * 2
	offset += 2
	if id&0x80 != 0 {
		if len(block)-offset < 2 {
			return 0, 0, 0, 0, errWavPackDSD
		}
		length += int(block[offset])<<9 | int(block[offset+1])<<17
		offset += 2
	}
	if id&0x40 != 0 {
		if length == 0 {
			return 0, 0, 0, 0, errWavPackDSD
		}
		length--
	}
	if length > len(block)-offset || (length&1 != 0 && offset+length >= len(block)) {
		return 0, 0, 0, 0, errWavPackDSD
	}
	return id & 0x3f, length, offset, offset + length + length&1, nil
}

func isSupportedDSDRate(rate int) bool {
	for _, family := range []int{44100, 48000} {
		for _, multiplier := range []int{64, 128, 256, 512, 1024} {
			if rate == family*multiplier {
				return true
			}
		}
	}
	return false
}

func decodeWavPackDSDBlock(block wavPackDSDHeader) ([]byte, error) {
	codedChannels := block.channels
	if block.monoData {
		codedChannels = 1
	}
	count := uint64(block.blockSamples) * uint64(codedChannels)
	if count > uint64(math.MaxInt) {
		return nil, errWavPackDSD
	}
	if block.mode == 0 {
		if uint64(len(block.data)) != count {
			return nil, errWavPackDSD
		}
		out := append([]byte(nil), block.data...)
		if wavPackCRC(out) != block.crc {
			return nil, errWavPackDSD
		}
		if block.flags&wavPackFalseStereo != 0 && block.channels == 2 {
			out = duplicateWavPackDSD(out)
		}
		return out, nil
	}
	var decoded []byte
	var err error
	switch block.mode {
	case 1:
		decoded, err = decodeWavPackDSDFast(block)
	case 3:
		decoded, err = decodeWavPackDSDHigh(block)
	default:
		err = errWavPackDSD
	}
	if err != nil {
		return nil, err
	}
	if block.flags&wavPackFalseStereo != 0 && block.channels == 2 {
		decoded = duplicateWavPackDSD(decoded)
	}
	return decoded, nil
}

func duplicateWavPackDSD(input []byte) []byte {
	out := make([]byte, len(input)*2)
	for i, value := range input {
		out[2*i], out[2*i+1] = value, value
	}
	return out
}

func wavPackCRC(data []byte) uint32 {
	crc := ^uint32(0)
	for _, value := range data {
		crc += (crc << 1) + uint32(value)
	}
	return crc
}

const (
	wavPackMaxHistoryBits = 5
	wavPackMaxBytesPerBin = 1280
	wavPackSparseSymbols  = 64
	wavPackPTableBins     = 256
	wavPackPrecision      = 20
	wavPackValueOne       = 1 << wavPackPrecision
	wavPackPrecisionUse   = 12
)

type wavPackRange struct {
	low, high, value uint32
	data             []byte
	offset           int
	crc              uint32
}

func newWavPackRange(data []byte) (*wavPackRange, error) {
	if len(data) < 4 {
		return nil, errWavPackDSD
	}
	r := &wavPackRange{high: math.MaxUint32, data: data, crc: math.MaxUint32}
	for _, b := range data[:4] {
		r.value = r.value<<8 | uint32(b)
	}
	r.offset = 4
	return r, nil
}

func (r *wavPackRange) normalize() {
	for ((r.high^r.low)&0xff000000) == 0 && r.offset < len(r.data) {
		r.value = r.value<<8 | uint32(r.data[r.offset])
		r.offset++
		r.high = r.high<<8 | 0xff
		r.low <<= 8
	}
}

func (r *wavPackRange) reset() {
	if len(r.data)-r.offset >= 4 {
		r.value = binary.BigEndian.Uint32(r.data[r.offset:])
		r.offset += 4
	}
	r.low, r.high = 0, math.MaxUint32
}

func (r *wavPackRange) decodeByte(probabilities []byte, cumulative []uint16) (byte, error) {
	total := uint32(cumulative[255])
	if total == 0 {
		return 0, errWavPackDSD
	}
	mult := (r.high - r.low) / total
	if mult == 0 {
		r.reset()
		mult = r.high / total
	}
	index := (r.value - r.low) / mult
	if index >= total {
		return 0, errWavPackDSD
	}
	code := sort.Search(256, func(i int) bool { return uint32(cumulative[i]) > index })
	if code == 256 {
		return 0, errWavPackDSD
	}
	if code > 0 {
		r.low += uint32(cumulative[code-1]) * mult
	}
	r.high = r.low + uint32(probabilities[code])*mult - 1
	r.crc += (r.crc << 1) + uint32(code)
	r.normalize()
	return byte(code), nil
}

type wavPackDSDSymbol struct {
	end   uint16
	value byte
}

type wavPackDSDSparseBin struct {
	symbols [wavPackSparseSymbols]wavPackDSDSymbol
	count   int
}

func (r *wavPackRange) decodeSparseByte(symbols []wavPackDSDSymbol) (byte, error) {
	if len(symbols) == 0 {
		return 0, errWavPackDSD
	}
	total := uint32(symbols[len(symbols)-1].end)
	mult := (r.high - r.low) / total
	if mult == 0 {
		r.reset()
		mult = r.high / total
	}
	distance := r.value - r.low
	if distance >= total*mult {
		return 0, errWavPackDSD
	}

	// Search the scaled interval ends to avoid dividing the distance by mult.
	var symbol int
	switch len(symbols) {
	case 1:
	case 2:
		if distance >= uint32(symbols[0].end)*mult {
			symbol = 1
		}
	default:
		lo, hi := 0, len(symbols)-1
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			if uint32(symbols[mid].end)*mult <= distance {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		symbol = lo
	}
	entry := symbols[symbol]
	r.high = r.low + uint32(entry.end)*mult - 1
	if symbol > 0 {
		r.low += uint32(symbols[symbol-1].end) * mult
	}
	r.crc += (r.crc << 1) + uint32(entry.value)
	r.normalize()
	return entry.value, nil
}

func (r *wavPackRange) decodeLookupByte(cumulative *[256]uint16, lookup []byte) (byte, error) {
	total := uint32(len(lookup))
	if total == 0 {
		return 0, errWavPackDSD
	}
	mult := (r.high - r.low) / total
	if mult == 0 {
		r.reset()
		mult = r.high / total
	}
	index := (r.value - r.low) / mult
	if index >= total {
		return 0, errWavPackDSD
	}
	code := lookup[index]
	r.high = r.low + uint32(cumulative[code])*mult - 1
	if code != 0 {
		r.low += uint32(cumulative[code-1]) * mult
	}
	r.crc += (r.crc << 1) + uint32(code)
	r.normalize()
	return code, nil
}

func (r *wavPackRange) decodeDense(out []byte, cumulative []uint16, monoData bool) error {
	// The block reader already bounds the sum of the cumulative table totals.
	var storage [(1 << wavPackMaxHistoryBits) * wavPackMaxBytesPerBin]byte
	var lookups [1 << wavPackMaxHistoryBits][]byte
	bins := len(cumulative) / 256
	position := 0
	for bin := 0; bin < bins; bin++ {
		base := bin * 256
		table := (*[256]uint16)(cumulative[base:])
		end := position + int(table[255])
		lookup := storage[position:end]
		lookups[bin] = lookup
		start := 0
		for code, limit := range table {
			for i := start; i < int(limit); i++ {
				lookup[i] = byte(code)
			}
			start = int(limit)
		}
		position = end
	}

	p0, p1 := 0, 0
	for i := range out {
		bin := p0
		table := (*[256]uint16)(cumulative[bin*256:])
		code, err := r.decodeLookupByte(table, lookups[bin])
		if err != nil {
			return err
		}
		out[i] = code
		if monoData {
			p0 = int(code) & (bins - 1)
		} else {
			p0, p1 = p1, int(code)&(bins-1)
		}
	}
	return nil
}

func decodeWavPackDSDFast(block wavPackDSDHeader) ([]byte, error) {
	data := block.data
	if len(data) < 2 || data[0] > wavPackMaxHistoryBits {
		return nil, errWavPackDSD
	}
	bins := 1 << data[0]
	maxProbability, offset := int(data[1]), 2
	probabilities := make([]byte, bins*256)
	if maxProbability < 255 {
		out := 0
		for out < len(probabilities) && offset < len(data) {
			code := int(data[offset])
			offset++
			if code > maxProbability {
				count := code - maxProbability
				if count > len(probabilities)-out {
					return nil, errWavPackDSD
				}
				out += count
			} else if code != 0 {
				probabilities[out] = byte(code)
				out++
			} else {
				break
			}
		}
		if out < len(probabilities) || offset < len(data) && data[offset] != 0 {
			return nil, errWavPackDSD
		}
		if offset < len(data) {
			offset++
		}
	} else {
		if len(data)-offset < len(probabilities)+4 {
			return nil, errWavPackDSD
		}
		copy(probabilities, data[offset:offset+len(probabilities)])
		offset += len(probabilities)
	}
	cumulative := make([]uint16, bins*256)
	var sparseBins [1 << wavPackMaxHistoryBits]wavPackDSDSparseBin
	hasSparseBin := false
	total := 0
	for bin := 0; bin < bins; bin++ {
		sparse := &sparseBins[bin]
		sum := 0
		for code := 0; code < 256; code++ {
			probability := probabilities[bin*256+code]
			sum += int(probability)
			cumulative[bin*256+code] = uint16(sum)
			if probability != 0 {
				if sparse.count < len(sparse.symbols) {
					sparse.symbols[sparse.count] = wavPackDSDSymbol{
						end: uint16(sum), value: byte(code),
					}
				}
				sparse.count++
			}
		}
		if sum > 0 {
			hasSparseBin = hasSparseBin || sparse.count <= len(sparse.symbols)
			if total+sum > bins*wavPackMaxBytesPerBin {
				return nil, errWavPackDSD
			}
			total += sum
		}
	}
	if len(data)-offset < 4 {
		return nil, errWavPackDSD
	}
	r, _ := newWavPackRange(data[offset:])
	frames := uint64(block.blockSamples)
	codedChannels := block.channels
	if block.monoData {
		codedChannels = 1
	}
	if frames*uint64(codedChannels) > uint64(math.MaxInt) {
		return nil, errWavPackDSD
	}
	out := make([]byte, int(frames)*codedChannels)
	if hasSparseBin {
		p0, p1 := 0, 0
		for i := range out {
			bin := p0
			sparse := &sparseBins[bin]
			var code byte
			var err error
			if sparse.count <= len(sparse.symbols) {
				code, err = r.decodeSparseByte(sparse.symbols[:sparse.count])
			} else {
				cum := cumulative[bin*256 : (bin+1)*256]
				probs := probabilities[bin*256 : (bin+1)*256]
				code, err = r.decodeByte(probs, cum)
			}
			if err != nil {
				return nil, err
			}
			out[i] = code
			if block.monoData {
				p0 = int(code) & (bins - 1)
			} else {
				p0, p1 = p1, int(code)&(bins-1)
			}
		}
	} else if err := r.decodeDense(out, cumulative, block.monoData); err != nil {
		return nil, err
	}
	if r.crc != block.crc {
		return nil, errWavPackDSD
	}
	if block.flags&wavPackFalseStereo != 0 {
		return duplicateWavPackDSD(out), nil
	}
	return out, nil
}

type wavPackDSDFilter struct {
	f             [7]int32
	factor, value int32
	byte          byte
}

func decodeWavPackDSDHigh(block wavPackDSDHeader) ([]byte, error) {
	channels := 2
	if block.monoData {
		channels = 1
	}
	if len(block.data) < 2+channels*7+4 {
		return nil, errWavPackDSD
	}
	rateI, rateS := int(block.data[0]), int(block.data[1])
	if rateS != 20 {
		return nil, errWavPackDSD
	}
	ptable := make([]int32, wavPackPTableBins)
	value, rate := int32(0x808000), int32(rateI<<8)
	for c := (rate + 128) >> 8; c > 0; c-- {
		value += (int32(0x10000) - value) >> 3
	}
	for i := 0; i < wavPackPTableBins/2; i++ {
		ptable[i] = value
		ptable[wavPackPTableBins-1-i] = 0x100ffff - value
		if value > 0x010000 {
			rate += (rate*20 + 128) >> 8
			for c := (rate + 64) >> 7; c > 0; c-- {
				value += (int32(0x10000) - value) >> 3
			}
		}
	}
	filters := make([]wavPackDSDFilter, channels)
	off := 2
	for ch := range filters {
		for i := 0; i < 5; i++ {
			filters[ch].f[i+1] = int32(block.data[off]) << 12
			off++
		}
		filters[ch].factor = int32(int16(binary.LittleEndian.Uint16(block.data[off:])))
		off += 2
	}
	r, err := newWavPackRange(block.data[off:])
	if err != nil {
		return nil, err
	}
	frames := uint64(block.blockSamples)
	if frames*uint64(channels) > uint64(math.MaxInt) {
		return nil, errWavPackDSD
	}
	out := make([]byte, int(frames)*channels)
	for frame := uint64(0); frame < frames; frame++ {
		for ch := range filters {
			f := &filters[ch]
			f.value = f.f[1] - f.f[5] + ((f.f[6] * f.factor) >> 2)
		}
		for b := 0; b < 8; b++ {
			for ch := range filters {
				f := &filters[ch]
				idx := uint32((f.value >> (wavPackPrecision - wavPackPrecisionUse)) & 255)
				p := &ptable[idx]
				split := r.low + ((r.high-r.low)>>8)*uint32(*p>>16)
				if r.value <= split {
					r.high = split
					*p += (int32(0x010000fe) - *p) >> 3
					f.f[0] = -1
				} else {
					r.low = split + 1
					*p += (int32(0x00010000) - *p) >> 3
					f.f[0] = 0
				}
				r.normalize()
				f.value += f.f[6] * 8
				f.byte = f.byte<<1 | byte(f.f[0]&1)
				f.factor += (((f.value ^ f.f[0]) >> 31) | 1) & ((f.value ^ (f.value - f.f[6]*16)) >> 31)
				f.f[1] += (f.f[0]&wavPackValueOne - f.f[1]) >> 6
				f.f[2] += (f.f[0]&wavPackValueOne - f.f[2]) >> 4
				f.f[3] += (f.f[2] - f.f[3]) >> 4
				f.f[4] += (f.f[3] - f.f[4]) >> 4
				f.value = (f.f[4] - f.f[5]) >> 4
				f.f[5] += f.value
				f.f[6] += (f.value - f.f[6]) >> 3
				f.value = f.f[1] - f.f[5] + ((f.f[6] * f.factor) >> 2)
			}
		}
		for ch := range filters {
			v := filters[ch].byte
			out[int(frame)*channels+ch] = v
			r.crc += (r.crc << 1) + uint32(v)
			filters[ch].factor -= (filters[ch].factor + 512) >> 10
		}
	}
	if r.crc != block.crc {
		return nil, errWavPackDSD
	}
	if block.flags&wavPackFalseStereo != 0 {
		return duplicateWavPackDSD(out), nil
	}
	return out, nil
}
