package wma

import (
	"math"
	"math/bits"
	"sync"
)

type proBooks struct {
	delta, difference, vector4, vector2, vector1 codebook
	coeff                                        [2]codebook
}

func proPrefix(pairs [][2]uint16, bias int) codebook {
	book := make(codebook, len(pairs))
	var code uint32
	for _, row := range pairs {
		width := row[1]
		book[1<<width|code>>(32-width)] = int(row[0]) + bias
		code += 1 << (32 - width)
	}
	return book
}

func proPrefixColumns(symbols []uint16, widths []uint8, bias int) codebook {
	pairs := make([][2]uint16, len(symbols))
	for i, symbol := range symbols {
		pairs[i] = [2]uint16{symbol, uint16(widths[i])}
	}
	return proPrefix(pairs, bias)
}

var proCodebooks = sync.OnceValue(func() proBooks {
	return proBooks{
		delta: proPrefix(proScaleDelta[:], -60), difference: proPrefix(proScaleDiff[:], 0),
		vector4: proPrefixColumns(proVector4Symbols[:], proVector4Widths[:], -1),
		vector2: proPrefix(proVector2[:], -1), vector1: proPrefix(proVector1[:], 0),
		coeff: [2]codebook{proPrefixColumns(proCoef0Symbols[:], proCoef0Widths[:], 0), proPrefix(proCoef1[:], 0)},
	}
})

type proScale struct {
	saved      [28]int
	size, step int
}

type proGroup struct {
	channels [8]int
	count    int
	matrix   [64]float32
	enabled  [28]bool
}

func (d *Pro) readGroups(r *bitReader, channels []int, bands int) (groups [8]proGroup, count int, err error) {
	if len(d.past) == 1 {
		return groups, 0, nil
	}
	if r.read(1) != 0 {
		return groups, 0, unsupported("Pro channel transform")
	}
	var remaining [8]int
	n := copy(remaining[:], channels)
	for steps := 0; n > 0 && steps < len(channels) && r.err == nil; steps++ {
		var group proGroup
		kept := 0
		for _, c := range remaining[:n] {
			if n <= 2 || r.read(1) != 0 {
				group.channels[group.count] = c
				group.count++
			} else {
				remaining[kept] = c
				kept++
			}
		}
		n = kept
		if group.count < 2 {
			continue
		}
		if group.count == 2 {
			if r.read(1) != 0 {
				if r.read(1) != 0 {
					return groups, 0, unsupported("Pro stereo transform")
				}
				continue
			}
			factor := float32(1)
			if len(d.past) > 2 {
				factor = 181.0 / 256
			}
			group.matrix[0], group.matrix[1], group.matrix[2], group.matrix[3] = factor, -factor, factor, factor
		} else {
			if r.read(1) == 0 {
				continue
			}
			if r.read(1) != 0 {
				group.rotate(r)
			} else {
				size := group.count
				if size > 6 {
					return groups, 0, unsupported("Pro default transform for %d channels", size)
				}
				offset := [...]int{0, 0, 1, 5, 14, 30, 55}[size]
				copy(group.matrix[:], proMatrices[offset:offset+size*size])
			}
		}
		all := r.read(1) != 0
		for i := range bands {
			group.enabled[i] = all || r.read(1) != 0
		}
		groups[count] = group
		count++
	}
	return groups, count, r.err
}

func (g *proGroup) rotate(r *bitReader) {
	var angles [28]int
	n := g.count
	for i := range n * (n - 1) / 2 {
		angles[i] = r.read(6)
	}
	for i := range n {
		g.matrix[i*n+i] = float32(2*r.read(1) - 1)
	}
	offset := 0
	for i := 1; i < n; i++ {
		for other := range i {
			sine, cosine := math.Sincos(math.Pi * float64(angles[offset+other]) / 64)
			s, c := float32(sine), float32(cosine)
			for column := 0; column <= i; column++ {
				a, b := other*n+column, i*n+column
				x, y := g.matrix[a], g.matrix[b]
				g.matrix[a], g.matrix[b] = x*s-y*c, x*c+y*s
			}
		}
		offset += i
	}
}

func (d *Pro) applyGroup(group *proGroup, edges []int) {
	n := group.count
	for b, start := range edges[:len(edges)-1] {
		for i := start; i < edges[b+1]; i++ {
			if group.enabled[b] {
				var input [8]float32
				for k, c := range group.channels[:n] {
					input[k] = d.coefficients[c][i]
				}
				for k, c := range group.channels[:n] {
					var sum float32
					for j, value := range input[:n] {
						sum += value * group.matrix[k*n+j]
					}
					d.coefficients[c][i] = sum
				}
			} else if len(d.past) == 2 {
				for _, c := range group.channels[:n] {
					d.coefficients[c][i] *= 181.0 / 128
				}
			}
		}
	}
}

func (d *Pro) subframe(r *bitReader, channels []int, offset, length int,
	scale *[8]proScale, previous *[8]int) error {
	// A Pro stream with no enhancement-layer selector can still carry
	// length-delimited supplemental data. The base decoder resumes at
	// the end of that data.
	if r.read(1) != 0 {
		length := r.read(2)
		if length == 0 {
			width := r.read(4)
			length = r.read(width) + 1
		}
		r.skip(length)
		if r.err != nil {
			return r.err
		}
	}
	if r.read(1) != 0 {
		return malformed("reserved Pro subframe bit")
	}
	k := bits.Len(uint(d.frame/length)) - 1
	shape := &d.shapes[k]
	bands := len(shape.edges) - 1
	groups, count, err := d.readGroups(r, channels, bands)
	if err != nil {
		return err
	}
	var tx [8]bool
	any := false
	for _, c := range channels {
		clear(d.coefficients[c][:length])
		tx[c] = r.read(1) != 0
		any = any || tx[c]
	}
	if !any {
		for _, c := range channels {
			d.synthesize(c, offset, length, shape, previous, false)
		}
		return r.err
	}
	limits := [8]int{}
	explicit := r.read(1) != 0
	for _, c := range channels {
		limits[c] = length
		if explicit {
			limits[c] = r.read(bits.Len(uint(length/4))) * 4
			if limits[c] > length {
				return malformed("invalid Pro coefficient limit")
			}
		}
	}
	delta := int(readLosslessSigned(r, 6))
	quant := 90 * d.depth >> 4
	quant += delta
	if delta == -32 || delta == 31 {
		sign := 1
		if delta < 0 {
			sign = -1
		}
		for r.err == nil {
			part := r.read(5)
			quant += sign * part
			if part != 31 {
				break
			}
		}
	}
	var steps [8]int
	width := 0
	if len(channels) > 1 {
		width = r.read(3)
	}
	for _, c := range channels {
		steps[c] = quant
		if len(channels) > 1 && r.read(1) != 0 {
			steps[c] += 1 + r.read(width)
		}
	}
	var factors [8][28]int
	for _, c := range channels {
		if err := d.readScale(r, shape, k, offset == 0, &scale[c], factors[c][:bands]); err != nil {
			return err
		}
	}
	for _, c := range channels {
		if tx[c] {
			if err := readProCoefficients(r, d.coefficients[c][:length], limits[c], explicit); err != nil {
				return err
			}
		}
	}
	for i := range count {
		d.applyGroup(&groups[i], shape.edges)
	}
	for _, c := range channels {
		top := factors[c][0]
		for _, f := range factors[c][:bands] {
			top = max(top, f)
		}
		for b, from := range shape.edges[:bands] {
			exponent := steps[c] - (top-factors[c][b])*scale[c].step
			gain := float32(math.Pow(10, float64(exponent)/20))
			if math.IsInf(float64(gain), 0) {
				return malformed("Pro scale factor overflows")
			}
			for i := from; i < shape.edges[b+1]; i++ {
				d.coefficients[c][i] *= gain
			}
		}
		d.synthesize(c, offset, length, shape, previous, true)
	}
	return r.err
}

func (d *Pro) readScale(r *bitReader, shape *proShape, k int, first bool, scale *proScale, work []int) error {
	if scale.step != 0 {
		old := d.shapes[scale.size].edges
		previous := 0
		for b := range work {
			middle := (shape.edges[b] + shape.edges[b+1] - 1) << k >> 1
			for previous+2 < len(old) && old[previous+1]<<scale.size < middle {
				previous++
			}
			work[b] = scale.saved[previous]
		}
	}
	if !first && r.read(1) == 0 {
		return r.err
	}
	books := proCodebooks()
	if scale.step == 0 {
		scale.step = r.read(2) + 1
		value := 45 / scale.step
		for b := range work {
			value += books.delta.read(r)
			work[b] = value
		}
	} else {
		for b := 0; b < len(work) && r.err == nil; b++ {
			symbol := books.difference.read(r)
			if symbol == 1 {
				break
			}
			level, positive := 0, 0
			if symbol == 0 {
				packed := r.read(14)
				b += (packed >> 1) & 31
				level, positive = packed>>6, packed&1
			} else {
				b += int(proScaleRuns[symbol])
				level, positive = int(proScaleLevels[symbol]), r.read(1)
			}
			if b >= len(work) {
				return malformed("Pro scale difference crosses the last band")
			}
			work[b] += (2*positive - 1) * level
		}
	}
	copy(scale.saved[:], work)
	scale.size = k
	return r.err
}

func proMagnitude(r *bitReader) int {
	width := 8
	if r.read(1) != 0 {
		width = 16
		if r.read(1) != 0 {
			width = 24
			if r.read(1) != 0 {
				width = 31
			}
		}
	}
	return r.read(width)
}

func readProVector(r *bitReader, books proBooks) (values [4]int) {
	symbol := books.vector4.read(r)
	if symbol >= 0 {
		for i := range values {
			values[i] = (symbol >> ((3 - i) * 4)) & 15
		}
		return values
	}
	for i := 0; i < 4; i += 2 {
		pair := books.vector2.read(r)
		if pair >= 0 {
			values[i], values[i+1] = pair>>4, pair&15
			continue
		}
		for j := i; j < i+2; j++ {
			values[j] = books.vector1.read(r)
			if values[j] == 100 {
				values[j] += proMagnitude(r)
			}
		}
	}
	return values
}

func readProCoefficients(r *bitReader, coeff []float32, limit int, explicit bool) error {
	books := proCodebooks()
	table := r.read(1)
	i, zeros := 0, 0
	tail := false
	for i+3 < limit && (!tail || explicit) && r.err == nil {
		for _, value := range readProVector(r, books) {
			if value != 0 {
				coeff[i] = float32(2*r.read(1)-1) * float32(value)
				zeros = 0
			} else {
				zeros++
				tail = tail || zeros > len(coeff)>>8
			}
			i++
		}
	}
	runs := [2][]uint16{proCoef0Runs[:], proCoef1Runs[:]}[table]
	levels := [2][]float32{proCoef0Levels[:], proCoef1Levels[:]}[table]
	for ; i < len(coeff) && r.err == nil; i++ {
		symbol := books.coeff[table].read(r)
		if symbol == 1 {
			break
		}
		level := levels[symbol]
		run := int(runs[symbol])
		if symbol == 0 {
			level = float32(proMagnitude(r))
			if r.read(1) != 0 {
				if r.read(1) == 0 {
					run = r.read(2) + 1
				} else {
					if r.read(1) != 0 {
						return malformed("invalid Pro coefficient escape")
					}
					run = r.read(bits.Len(uint(len(coeff)-1))) + 4
				}
			}
		}
		i += run
		if i >= len(coeff) {
			return malformed("Pro coefficient run crosses the subframe boundary")
		}
		coeff[i] = level * float32(2*r.read(1)-1)
	}
	return r.err
}
