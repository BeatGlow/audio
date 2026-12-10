package dts

import "fmt"

type xllScalableChannel struct {
	width  int
	adjust int
	shift  int
}

// Table 8-4. The LSB byte count applies to every segment of this set.
func (b *losslessBand) readScalable(r *bitReader, channels, precision int, plan *losslessPlan) error {
	size := r.Read(plan.sizeWidth)
	bitsPerSample := 0
	for i := range channels {
		width := int(r.Read(4))
		b.scalable[i].width = width
		bitsPerSample += width
	}
	for i := range channels {
		b.scalable[i].adjust = int(r.Read(4))
	}
	if r.Err != nil || size != uint32((bitsPerSample*plan.samplesPerSegment+7)/8) {
		return fmt.Errorf("%w: XLL scalable LSB extent disagrees with channel widths", ErrInvalid)
	}
	b.lsbBytes = int(size)
	for i := range channels {
		params := &b.scalable[i]
		// §8.6.1. A variable, adjusted split keeps an extra LSB bit
		// for dither carry and shifts the MSB by one fewer place.
		params.shift = params.width + params.adjust
		if params.width != 0 && params.adjust != 0 {
			params.shift--
		}
		if plan.fixedLSBWidth != 0 {
			if params.width != plan.fixedLSBWidth || params.adjust != 0 {
				return fmt.Errorf("%w: XLL fixed split with variable or adjusted LSB widths", ErrUnsupported)
			}
			params.shift = plan.fixedLSBWidth
		}
		if params.shift > precision {
			return fmt.Errorf("%w: XLL scalable split exceeds PCM resolution", ErrInvalid)
		}
	}
	return nil
}

func (s *xllSetDecoder) unpack(segment []byte, start, count int) error {
	// §8.4.3 and §8.5.2.5 locate the LSB payload at the end of this
	// set's NAVI extent. This profile has no optional band checksums.
	end := len(segment) - s.band.lsbBytes
	if end <= 0 {
		return fmt.Errorf("%w: XLL LSB extent leaves no MSB data", ErrInvalid)
	}
	if err := s.coding.unpack(segment[:end], s.width, start, count, &s.band, s.planes); err != nil {
		return err
	}
	if end == len(segment) {
		return nil
	}
	r := bitsIn(segment[end:])
	for i, plane := range s.lsbs {
		if width := s.band.scalable[i].width; width != 0 {
			for n := start; n < start+count; n++ {
				plane[n] = int32(r.Read(width))
			}
		}
	}
	if rest := r.End - r.Pos; rest > 32 {
		r.Skip(rest - 32) // Only the last 32 bits are checked, as before.
	}
	if r.Err != nil || r.Read(r.End-r.Pos) != 0 {
		return fmt.Errorf("%w: invalid XLL LSB data or padding", ErrInvalid)
	}
	return nil
}
