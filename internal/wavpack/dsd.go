package wavpack

import (
	"encoding/binary"
	"math"
	"sort"

	"github.com/BeatGlow/audio/media"
)

var errWavPackDSD = media.Corruptf("invalid WavPack DSD block")

// DSDPayload holds the encoded DSD bytes and the fields needed to decode them.
type DSDPayload struct {
	Data     []byte
	Frames   uint32
	CRC      uint32
	Mode     byte
	Channels int
}

// DecodeDSD restores the packed DSD bytes of an audio block.
func DecodeDSD(block DSDPayload) ([]byte, error) {
	count := uint64(block.Frames) * uint64(block.Channels)
	if count > uint64(math.MaxInt) {
		return nil, errWavPackDSD
	}
	if block.Mode == 0 {
		if uint64(len(block.Data)) != count {
			return nil, errWavPackDSD
		}
		out := append([]byte(nil), block.Data...)
		if wavPackCRC(out) != block.CRC {
			return nil, errWavPackDSD
		}
		return out, nil
	}
	var decoded []byte
	var err error
	switch block.Mode {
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
	return decoded, nil
}

func wavPackCRC(data []byte) uint32 {
	crc := ^uint32(0)
	for _, value := range data {
		crc += (crc << 1) + uint32(value)
	}
	return crc
}

const (
	wavPackMaxHistoryBits   = 5
	wavPackMaxBytesPerBin   = 1280
	wavPackSparseSymbols    = 64
	wavPackPTableBins       = 256
	wavPackProbabilityDecay = 8
	wavPackPrecision        = 20
	wavPackValueOne         = 1 << wavPackPrecision
	wavPackPrecisionUse     = 12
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

func decodeWavPackDSDFast(block DSDPayload) ([]byte, error) {
	data := block.Data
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
	// For large blocks with only broad distributions, decoding through full
	// lookup tables repays the setup cost even below the usual sparse cutoff.
	lookupCutoff := wavPackSparseSymbols
	if uint64(block.Frames)*uint64(block.Channels) >= 4096 {
		lookupCutoff = 8
	}
	hasSmallBin := false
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
			hasSmallBin = hasSmallBin || sparse.count <= lookupCutoff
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
	frames := uint64(block.Frames)
	codedChannels := block.Channels
	if frames*uint64(codedChannels) > uint64(math.MaxInt) {
		return nil, errWavPackDSD
	}
	out := make([]byte, int(frames)*codedChannels)
	if hasSmallBin {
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
			if codedChannels == 1 {
				p0 = int(code) & (bins - 1)
			} else {
				p0, p1 = p1, int(code)&(bins-1)
			}
		}
	} else if err := r.decodeDense(out, cumulative, codedChannels == 1); err != nil {
		return nil, err
	}
	if r.crc != block.CRC {
		return nil, errWavPackDSD
	}
	return out, nil
}

type wavPackDSDFilter struct {
	f             [7]int32
	factor, value int32
	byte          byte
}

func decodeWavPackDSDHigh(block DSDPayload) ([]byte, error) {
	channels := block.Channels
	if len(block.Data) < 2+channels*7+4 {
		return nil, errWavPackDSD
	}
	rateI, rateS := int(block.Data[0]), int(block.Data[1])
	if rateS != 20 {
		return nil, errWavPackDSD
	}
	ptable := make([]int32, wavPackPTableBins)
	value, rate := int32(0x808000), int32(rateI<<8)
	for c := (rate + 128) >> 8; c > 0; c-- {
		value += (int32(0x10000) - value) >> wavPackProbabilityDecay
	}
	for i := 0; i < wavPackPTableBins/2; i++ {
		ptable[i] = value
		ptable[wavPackPTableBins-1-i] = 0x100ffff - value
		if value > 0x010000 {
			rate += (rate*20 + 128) >> 8
			for c := (rate + 64) >> 7; c > 0; c-- {
				value += (int32(0x10000) - value) >> wavPackProbabilityDecay
			}
		}
	}
	filters := make([]wavPackDSDFilter, channels)
	off := 2
	for ch := range filters {
		for i := 0; i < 5; i++ {
			filters[ch].f[i+1] = int32(block.Data[off]) << 12
			off++
		}
		filters[ch].factor = int32(int16(binary.LittleEndian.Uint16(block.Data[off:])))
		off += 2
	}
	r, err := newWavPackRange(block.Data[off:])
	if err != nil {
		return nil, err
	}
	frames := uint64(block.Frames)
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
					*p += (int32(0x010000fe) - *p) >> wavPackProbabilityDecay
					f.f[0] = -1
				} else {
					r.low = split + 1
					*p += (int32(0x00010000) - *p) >> wavPackProbabilityDecay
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
	if r.crc != block.CRC {
		return nil, errWavPackDSD
	}
	return out, nil
}
