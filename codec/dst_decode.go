package codec

// This decoder follows the clean-room DST syntax in aclater/sacd-spec,
// licensed CC BY 4.0. The conformance vectors are CC0 1.0.

import (
	"errors"
	"fmt"
	"math/bits"
)

const (
	dstFrameBits  = 37632
	dstFrameBytes = dstFrameBits / 8
)

var errInvalidDST = errors.New("invalid DST frame")

type dstBitReader struct {
	data []byte
	pos  int
}

func (r *dstBitReader) read(width int) (int, error) {
	if width < 0 || width > 32 || r.pos+width > len(r.data)*8 {
		return 0, errInvalidDST
	}
	value := 0
	for range width {
		value = value<<1 | int((r.data[r.pos/8]>>(7-r.pos%8))&1)
		r.pos++
	}
	return value, nil
}

func (r *dstBitReader) bit() (int, error) { return r.read(1) }

func dstBitWidth(n int) int {
	if n <= 0 {
		return 0
	}
	return bits.Len(uint(n))
}

func dstSigned(value, width int) int {
	if value&(1<<(width-1)) != 0 {
		return value - 1<<width
	}
	return value
}

func dstFloorDiv(n, d int) int {
	q := n / d
	if n < 0 && n%d != 0 {
		q--
	}
	return q
}

func dstRice(r *dstBitReader, m int) (int, error) {
	q := 0
	for {
		b, err := r.bit()
		if err != nil {
			return 0, err
		}
		if b == 1 {
			break
		}
		q++
	}
	low, err := r.read(m)
	if err != nil {
		return 0, err
	}
	u := q<<m | low
	if u == 0 {
		return 0, nil
	}
	negative, err := r.bit()
	if err != nil {
		return 0, err
	}
	if negative != 0 {
		return -u, nil
	}
	return u, nil
}

type dstSegmentation struct {
	ends   [][]int
	shared bool
}

func readDSTSegmentation(r *dstBitReader, channels, minimum, maximum int) (dstSegmentation, error) {
	sharedBit, err := r.bit()
	if err != nil {
		return dstSegmentation{}, err
	}
	shared := sharedBit != 0
	if !shared && minimum == 128 {
		maximum--
	}
	count := channels
	if shared {
		count = 1
	}
	result := dstSegmentation{ends: make([][]int, count), shared: shared}
	resolution := 0
	for ch := range count {
		remaining := dstFrameBytes - minimum
		end := 0
		for n := 0; ; n++ {
			done, err := r.bit()
			if err != nil {
				return dstSegmentation{}, err
			}
			if done != 0 {
				result.ends[ch] = append(result.ends[ch], dstFrameBits)
				break
			}
			if n == maximum {
				return dstSegmentation{}, errInvalidDST
			}
			if resolution == 0 {
				resolution, err = r.read(dstBitWidth(dstFrameBytes - minimum))
				if err != nil || resolution == 0 || resolution > dstFrameBytes-minimum {
					return dstSegmentation{}, errInvalidDST
				}
			}
			width := dstBitWidth(remaining / resolution)
			length, err := r.read(width)
			if err != nil {
				return dstSegmentation{}, err
			}
			segmentBytes := resolution * length
			if segmentBytes < minimum || segmentBytes > remaining {
				return dstSegmentation{}, errInvalidDST
			}
			remaining -= segmentBytes
			end += segmentBytes * 8
			result.ends[ch] = append(result.ends[ch], end)
		}
	}
	return result, nil
}

func (s dstSegmentation) segmentCount(ch int) int {
	index := ch
	if s.shared {
		index = 0
	}
	return len(s.ends[index])
}

func (s dstSegmentation) boundaries(ch int) []int {
	index := ch
	if s.shared {
		index = 0
	}
	return s.ends[index]
}

func readDSTMapping(r *dstBitReader, segmentation dstSegmentation, channels, maxTables int) ([][]int, int, error) {
	sharedBit, err := r.bit()
	if err != nil {
		return nil, 0, err
	}
	shared := sharedBit != 0
	mapping := make([][]int, channels)
	tables := 1
	readIndex := func() (int, error) {
		index, err := r.read(dstBitWidth(tables))
		if err != nil || index > tables {
			return 0, errInvalidDST
		}
		if index == tables {
			tables++
		}
		return index, nil
	}
	if shared {
		count := segmentation.segmentCount(0)
		mapping[0] = make([]int, count)
		mapping[0][0] = 0
		for i := 1; i < count; i++ {
			mapping[0][i], err = readIndex()
			if err != nil {
				return nil, 0, err
			}
		}
		for ch := 1; ch < channels; ch++ {
			if segmentation.segmentCount(ch) != count {
				return nil, 0, errInvalidDST
			}
			mapping[ch] = append([]int(nil), mapping[0]...)
		}
	} else {
		for ch := range channels {
			count := segmentation.segmentCount(ch)
			mapping[ch] = make([]int, count)
			for seg := range count {
				if ch == 0 && seg == 0 {
					continue
				}
				mapping[ch][seg], err = readIndex()
				if err != nil {
					return nil, 0, err
				}
			}
		}
	}
	if tables > maxTables {
		return nil, 0, errInvalidDST
	}
	return mapping, tables, nil
}

type dstFilter struct {
	coefficients []int
}

func readDSTFilters(r *dstBitReader, count int) ([]dstFilter, error) {
	filters := make([]dstFilter, count)
	for f := range count {
		orderValue, err := r.read(7)
		if err != nil {
			return nil, err
		}
		order := orderValue + 1
		coded, err := r.bit()
		if err != nil {
			return nil, err
		}
		coefficients := make([]int, order)
		if coded == 0 {
			for i := range order {
				value, err := r.read(9)
				if err != nil {
					return nil, err
				}
				coefficients[i] = dstSigned(value, 9)
			}
		} else {
			method, err := r.read(2)
			if err != nil || method == 3 || method+1 >= order {
				return nil, errInvalidDST
			}
			k := method + 1
			for i := range k {
				value, err := r.read(9)
				if err != nil {
					return nil, err
				}
				coefficients[i] = dstSigned(value, 9)
			}
			m, err := r.read(3)
			if err != nil {
				return nil, err
			}
			weights := [][]int{{-8}, {-16, 8}, {-9, -5, 6}}[method]
			for i := k; i < order; i++ {
				residual, err := dstRice(r, m)
				if err != nil {
					return nil, err
				}
				prediction := 0
				for j, weight := range weights {
					prediction += weight * coefficients[i-1-j]
				}
				coefficients[i] = residual - dstFloorDiv(prediction+4, 8)
				if coefficients[i] < -256 || coefficients[i] > 255 {
					return nil, errInvalidDST
				}
			}
		}
		filters[f] = dstFilter{coefficients: coefficients}
	}
	return filters, nil
}

func readDSTTables(r *dstBitReader, count int) ([][]int, error) {
	tables := make([][]int, count)
	for table := range count {
		lengthValue, err := r.read(6)
		if err != nil {
			return nil, err
		}
		length := lengthValue + 1
		values := make([]int, length)
		if length == 1 {
			values[0] = 128
			tables[table] = values
			continue
		}
		coded, err := r.bit()
		if err != nil {
			return nil, err
		}
		if coded == 0 {
			for i := range length {
				value, err := r.read(7)
				if err != nil {
					return nil, err
				}
				values[i] = value + 1
			}
		} else {
			method, err := r.read(2)
			if err != nil || method == 3 || method+1 >= length {
				return nil, errInvalidDST
			}
			k := method + 1
			for i := range k {
				value, err := r.read(7)
				if err != nil {
					return nil, err
				}
				values[i] = value + 1
			}
			m, err := r.read(3)
			if err != nil {
				return nil, err
			}
			weights := [][]int{{-8}, {-16, 8}, {-24, 24, -8}}[method]
			for i := k; i < length; i++ {
				residual, err := dstRice(r, m)
				if err != nil {
					return nil, err
				}
				prediction := 0
				for j, weight := range weights {
					prediction += weight * values[i-1-j]
				}
				values[i] = residual - dstFloorDiv(prediction+4, 8)
				if values[i] < 1 || values[i] > 128 {
					return nil, errInvalidDST
				}
			}
		}
		tables[table] = values
	}
	return tables, nil
}

type dstArithmetic struct {
	code  []byte
	width int
	ptr   int
	a, c  int
}

func (a *dstArithmetic) codeBit() int {
	if a.ptr >= a.width {
		return 0
	}
	bit := int((a.code[a.ptr/8] >> (7 - a.ptr%8)) & 1)
	a.ptr++
	return bit
}

func (a *dstArithmetic) symbol(probability int) int {
	q := a.a >> 8
	if a.a&0x80 != 0 {
		q |= 1
	}
	width0 := q * probability
	width1 := a.a - width0
	symbol := 1
	if a.c >= width1 {
		symbol = 0
		a.c -= width1
		a.a = width0
	} else {
		a.a = width1
	}
	for a.a < 2048 {
		a.a <<= 1
		a.c = a.c<<1 | a.codeBit()
	}
	return symbol
}

func decodeDSTFrame(frame []byte, channels int) ([]byte, error) {
	if len(frame) <= 1 || channels < 1 || channels > 6 {
		return nil, errInvalidDST
	}
	out := make([]byte, dstFrameBytes*channels)
	r := dstBitReader{data: frame}
	coded, err := r.bit()
	if err != nil {
		return nil, err
	}
	if coded == 0 {
		if _, err := r.bit(); err != nil {
			return nil, err
		}
		stuffing, err := r.read(6)
		if err != nil || stuffing != 0 {
			return nil, errInvalidDST
		}
		copy(out, frame[1:])
		return out, nil
	}

	sameSegmentation, err := r.bit()
	if err != nil {
		return nil, err
	}
	filtersSeg, err := readDSTSegmentation(&r, channels, 128, 4)
	if err != nil {
		return nil, err
	}
	ptablesSeg := filtersSeg
	if sameSegmentation == 0 {
		ptablesSeg, err = readDSTSegmentation(&r, channels, 4, 7)
		if err != nil {
			return nil, err
		}
	}

	sameMapping, err := r.bit()
	if err != nil {
		return nil, err
	}
	filterMap, filterCount, err := readDSTMapping(&r, filtersSeg, channels, 2*channels)
	if err != nil {
		return nil, err
	}
	ptableMap := filterMap
	ptableCount := filterCount
	if sameMapping == 0 {
		ptableMap, ptableCount, err = readDSTMapping(&r, ptablesSeg, channels, 2*channels)
		if err != nil {
			return nil, err
		}
	} else {
		for ch := range channels {
			if filtersSeg.segmentCount(ch) != ptablesSeg.segmentCount(ch) {
				return nil, errInvalidDST
			}
		}
	}

	half := make([]bool, channels)
	for ch := range channels {
		value, err := r.bit()
		if err != nil {
			return nil, err
		}
		half[ch] = value != 0
	}
	filters, err := readDSTFilters(&r, filterCount)
	if err != nil {
		return nil, err
	}
	tables, err := readDSTTables(&r, ptableCount)
	if err != nil {
		return nil, err
	}
	headerBits := r.pos
	codeWidth := len(frame)*8 - headerBits
	if codeWidth > 0 && (frame[headerBits/8]>>(7-headerBits%8))&1 != 0 {
		return nil, errInvalidDST
	}
	code := frame[headerBits/8:]
	codeBitOffset := headerBits % 8
	if codeBitOffset != 0 {
		shifted := make([]byte, len(code))
		for i := range shifted {
			left := code[i] << codeBitOffset
			var right byte
			if i+1 < len(code) {
				right = code[i+1] >> (8 - codeBitOffset)
			}
			shifted[i] = left | right
		}
		code = shifted
	}
	initial := 0
	for i := 1; i <= 12; i++ {
		value := 0
		if i < codeWidth {
			value = int((code[i/8] >> (7 - i%8)) & 1)
		}
		initial = initial<<1 | value
	}
	if initial == 4095 {
		return nil, errInvalidDST
	}
	arithmetic := dstArithmetic{code: code, width: codeWidth, ptr: 13, a: 4095, c: initial}
	first := filters[0].coefficients[0] & 127
	probX := bits.Reverse8(uint8(first)) >> 1
	arithmetic.symbol(int(probX) + 1)

	history := make([][128]byte, channels)
	filterEnds := make([][]int, channels)
	ptableEnds := make([][]int, channels)
	for ch := range channels {
		filterEnds[ch] = filtersSeg.boundaries(ch)
		ptableEnds[ch] = ptablesSeg.boundaries(ch)
		for i := 1; i < 128; i += 2 {
			history[ch][i] = 1
		}
	}
	filterSegment := make([]int, channels)
	ptableSegment := make([]int, channels)
	halfLength := make([]int, channels)
	for ch := range channels {
		if half[ch] {
			halfLength[ch] = len(filters[filterMap[ch][0]].coefficients)
		}
	}
	for n := 0; n < dstFrameBits; n++ {
		for ch := range channels {
			for filterSegment[ch] < len(filterEnds[ch])-1 && n >= filterEnds[ch][filterSegment[ch]] {
				filterSegment[ch]++
			}
			for ptableSegment[ch] < len(ptableEnds[ch])-1 && n >= ptableEnds[ch][ptableSegment[ch]] {
				ptableSegment[ch]++
			}
			filter := filters[filterMap[ch][filterSegment[ch]]].coefficients
			prediction := 0
			for i, coefficient := range filter {
				if history[ch][i] != 0 {
					prediction += coefficient
				} else {
					prediction -= coefficient
				}
			}
			if prediction == 32768 {
				prediction = -32768
			}
			p := 128
			if n >= halfLength[ch] {
				probabilities := tables[ptableMap[ch][ptableSegment[ch]]]
				index := absInt(prediction) / 8
				if index >= len(probabilities) {
					index = len(probabilities) - 1
				}
				p = probabilities[index]
			}
			e := arithmetic.symbol(p)
			sign := 0
			if prediction < 0 {
				sign = 1
			}
			y := byte(e ^ sign)
			for i := len(history[ch]) - 1; i > 0; i-- {
				history[ch][i] = history[ch][i-1]
			}
			history[ch][0] = y
			if y != 0 {
				out[n/8*channels+ch] |= 1 << (7 - n%8)
			}
		}
	}
	if codeWidth-arithmetic.ptr > 7 {
		return nil, errInvalidDST
	}
	return out, nil
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func decodeDSTFrameChecked(frame []byte, channels int) ([]byte, error) {
	decoded, err := decodeDSTFrame(frame, channels)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidDST, err)
	}
	return decoded, nil
}
