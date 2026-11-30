package wma

import (
	"encoding/binary"
	"io"
	"math/bits"
	"slices"

	"github.com/BeatGlow/audio"
)

// Lossless decodes WMA Lossless using the packet, tiling, and integer
// prediction syntax documented in the WMA Lossless bitstream notes.
type Lossless struct {
	format                                 audio.Format
	align, frameBits, packetBits, tileBits int
	flags                                  uint16
	seq                                    int
	carry                                  carryBits
	pcm, tile                              audio.Buffer[int32]
	channels                               []losslessChannel
	filtered                               bool
	ac                                     []int16
	acShift                                int
	joint                                  bool
	multi                                  losslessPredictor
	multiCurrent                           [][]int16
	meanShift                              int
	quant                                  int32
}

type losslessChannel struct {
	mean      uint32
	speed     int32
	acHistory [16]int32
	filters   []losslessPredictor
}

type losslessPredictor struct {
	shift   int
	taps    []int16
	history []int32
	update  []int32
	recent  int
}

func OpenLossless(config []byte) (*Lossless, error) {
	if len(config) < 36 || binary.LittleEndian.Uint16(config[16:]) < 18 {
		return nil, io.ErrUnexpectedEOF
	}
	le := binary.LittleEndian
	channels, depth := int(le.Uint16(config[2:])), int(le.Uint16(config[18:]))
	rate, align := le.Uint32(config[4:]), int(le.Uint16(config[12:]))
	flags := le.Uint16(config[32:])
	if channels < 1 || channels > 8 || depth != 16 && depth != 24 || rate == 0 || rate > 192000 {
		return nil, unsupported("Lossless format with %d channels, %d bits and %d Hz", channels, depth, rate)
	}
	tileBits := int(flags >> 3 & 7)
	if tileBits > 5 || align == 0 {
		return nil, malformed("invalid Lossless subframe or packet size")
	}
	frameBits := 13
	switch {
	case rate <= 16000:
		frameBits = 9
	case rate <= 22050:
		frameBits = 10
	case rate <= 48000:
		frameBits = 11
	case rate <= 96000:
		frameBits = 12
	}
	frameBits += [...]int{0, 1, -1, -2}[flags>>1&3]
	mask := le.Uint32(config[20:])
	if mask>>18 != 0 || channels == 1 {
		mask = 0
	}
	d := &Lossless{
		format: audio.Format{
			RateHz: int(rate), Layout: audio.LayoutFromMask(channels, mask),
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: depth},
		},
		align: align, frameBits: frameBits, packetBits: bits.Len(uint(align)) + 3,
		tileBits: tileBits, flags: flags, seq: -1,
		carry: carryBits{limit: 8 << 20},
		pcm:   make(audio.Buffer[int32], channels), tile: make(audio.Buffer[int32], channels),
		channels: make([]losslessChannel, channels),
	}
	for ch := range d.pcm {
		d.pcm[ch] = make([]int32, 1<<frameBits)
	}
	return d, nil
}

func (d *Lossless) PCMFormat() audio.Format { return d.format.Clone() }

func (d *Lossless) Decode(packet []byte, emit func(audio.Buffer[int32]) error) error {
	if len(packet) != d.align {
		return malformed("Lossless packet size %d, want %d", len(packet), d.align)
	}
	r := packetBits(packet)
	seq := r.read(4)
	r.read(2) // Seekable frame and splice flags.
	next := r.read(d.packetBits)
	if r.err != nil {
		return r.err
	}
	if d.seq >= 0 && seq != (d.seq+1)&15 {
		return malformed("Lossless packet sequence discontinuity")
	}
	d.seq = seq
	continuation := min(next, r.end-r.pos)
	if d.carry.size != 0 {
		if err := d.carry.append(&r, continuation); err != nil {
			return err
		}
	} else {
		if continuation != 0 {
			return malformed("Lossless packet starts with a missing frame")
		}
	}
	if r.pos == r.end {
		return nil
	}
	if err := d.Drain(emit); err != nil {
		return err
	}
	return d.carry.append(&r, r.end-r.pos)
}

func (d *Lossless) Drain(emit func(audio.Buffer[int32]) error) error {
	r := bitReader{data: d.carry.data, end: d.carry.size}
	for r.pos < r.end {
		more, err := d.frame(&r, emit)
		if err != nil {
			return err
		}
		if !more {
			break
		}
	}
	d.carry.clear()
	return nil
}

func (d *Lossless) frame(r *bitReader, emit func(audio.Buffer[int32]) error) (bool, error) {
	prefix := d.flags&0x40 != 0
	end := r.end
	if prefix {
		start := r.pos
		length := r.read(d.packetBits)
		if length < d.packetBits+2 || length > end-start {
			return false, malformed("invalid Lossless frame length")
		}
		r.end = start + length
		defer func() { r.end = end }()
	}
	sizes, err := d.tiles(r)
	if err != nil {
		return false, err
	}
	if d.flags&0x80 != 0 {
		r.read(8) // Dynamic range control.
	}
	n := 1 << d.frameBits
	startSkip, endSkip := 0, 0
	if r.read(1) != 0 {
		if r.read(1) != 0 {
			startSkip = r.read(d.frameBits + 1)
		}
		if r.read(1) != 0 {
			endSkip = r.read(d.frameBits + 1)
		}
	}
	if startSkip+endSkip > n {
		return false, malformed("Lossless frame trim exceeds its sample count")
	}
	at := 0
	for _, size := range sizes {
		for ch := range d.tile {
			d.tile[ch] = d.pcm[ch][at : at+size]
		}
		if err := d.decodeTile(r); err != nil {
			return false, err
		}
		at += size
	}
	if prefix {
		if r.end-r.pos != 2 {
			return false, malformed("Lossless frame length disagrees with its prefix")
		}
		r.read(1)
	}
	more := r.read(1) != 0
	if r.err != nil {
		return false, r.err
	}
	if n-endSkip > startSkip {
		for ch := range d.tile {
			d.tile[ch] = d.pcm[ch][startSkip : n-endSkip : n-endSkip]
		}
		if err := emit(d.tile); err != nil {
			return false, err
		}
	}
	return more, nil
}

func (d *Lossless) tiles(r *bitReader) ([]int, error) {
	var lengths [8][32]int
	var count, total [8]int
	channels, frame := len(d.channels), 1<<d.frameBits
	minimumTile := frame >> d.tileBits
	aligned := r.read(1) != 0 || d.tileBits == 0
	for {
		minimum := slices.Min(total[:channels])
		if minimum == frame {
			break
		}
		atMinimum := 0
		for _, length := range total[:channels] {
			if length == minimum {
				atMinimum++
			}
		}
		var uses [8]bool
		member := false
		for ch, length := range total[:channels] {
			if length == minimum {
				uses[ch] = aligned || atMinimum == 1 || frame-minimum == minimumTile || r.read(1) != 0
				member = member || uses[ch]
			}
		}
		size := minimumTile
		if frame-minimum != minimumTile {
			size *= r.read(d.tileBits) + 1
		}
		if !member || minimum+size > frame || r.err != nil {
			return nil, malformed("invalid Lossless tile layout")
		}
		for ch := range channels {
			if uses[ch] {
				if count[ch] == len(lengths[ch]) {
					return nil, malformed("too many Lossless tiles")
				}
				lengths[ch][count[ch]] = size
				count[ch]++
				total[ch] += size
			}
		}
	}
	for ch := 1; ch < channels; ch++ {
		if !slices.Equal(lengths[0][:count[0]], lengths[ch][:count[ch]]) {
			return nil, unsupported("unaligned Lossless tiles")
		}
	}
	return lengths[0][:count[0]], r.err
}

func (d *Lossless) decodeTile(r *bitReader) error {
	seekable := r.read(1) != 0
	if seekable {
		if err := d.readFilters(r); err != nil {
			return err
		}
	}
	raw := r.read(1) != 0
	var coded [8]bool
	var anyCoded bool
	if !raw {
		for ch := range d.channels {
			coded[ch] = r.read(1) != 0
			anyCoded = anyCoded || coded[ch]
		}
		if d.flags&0x100 != 0 && r.read(1) != 0 {
			return unsupported("Lossless LPC tile")
		}
		if !d.filtered {
			return malformed("Lossless tile has no predictor history")
		}
	}
	padding := 0
	if r.read(1) != 0 {
		padding = r.read(5)
	}
	depth := d.format.Encoding.Bits
	if padding > depth || raw && padding == depth {
		return malformed("invalid Lossless padding")
	}
	scale := d.quant
	if raw {
		scale = 1
		for _, plane := range d.tile {
			for i := range plane {
				plane[i] = readLosslessSigned(r, depth-padding)
			}
		}
	} else {
		d.decodeResiduals(r, coded, seekable)
		if d.multi.taps != nil {
			d.predictChannels(coded)
		}
		if d.joint && len(d.tile) == 2 && anyCoded {
			left, right := d.tile[0], d.tile[1]
			for i := range left {
				left[i] -= right[i] >> 1
				right[i] += left[i]
			}
		}
		if len(d.ac) > 0 {
			d.predictAC()
		}
	}
	for _, plane := range d.tile {
		for i, sample := range plane {
			shift := 32 - depth
			plane[i] = (sample * scale << (padding + shift)) >> shift
		}
	}
	return r.err
}

func (d *Lossless) readFilters(r *bitReader) error {
	if r.read(1) != 0 {
		return unsupported("Lossless arithmetic coding")
	}
	hasAC := r.read(1) != 0
	d.joint = r.read(1) != 0
	hasMulti := r.read(1) != 0
	d.ac = nil
	if hasAC {
		d.ac = make([]int16, r.read(4)+1)
		d.acShift = r.read(4)
		for i := range d.ac {
			d.ac[i] = int16(r.read(d.acShift) + 1)
		}
	}
	d.multi, d.multiCurrent = losslessPredictor{}, nil
	if hasMulti {
		channels := len(d.channels)
		order := 2 * (r.read(4) + 1)
		shift := r.read(4)
		window := order * channels
		d.multi = newLosslessPredictor(window, shift, window*channels)
		d.multiCurrent = make([][]int16, channels)
		transmitted := r.read(1) != 0
		if transmitted {
			width := bits.Len(uint(shift)) + 2
			for i := range d.multi.taps {
				d.multi.taps[i] = int16(r.read(width))
			}
			for i := range d.multiCurrent {
				d.multiCurrent[i] = make([]int16, i)
				for j := range d.multiCurrent[i] {
					d.multiCurrent[i][j] = int16(r.read(width))
				}
			}
		} else {
			for i := range d.multiCurrent {
				d.multiCurrent[i] = make([]int16, i)
			}
		}
	}
	seeded := r.read(1) != 0
	for ch := range d.channels {
		channel := &d.channels[ch]
		channel.mean, channel.acHistory = 0, [16]int32{}
		var orders [8]int
		n := r.read(3) + 1
		for i := range n {
			orders[i] = 8 * (r.read(7) + 1)
			if orders[i] > 256 {
				return malformed("Lossless predictor order exceeds 256")
			}
		}
		channel.filters = make([]losslessPredictor, n)
		for i, order := range orders[:n] {
			channel.filters[i] = newLosslessPredictor(order, r.read(4), order)
		}
		if seeded {
			for i := range channel.filters {
				if err := channel.filters[i].readInitialTaps(r); err != nil {
					return err
				}
			}
		}
	}
	d.meanShift = r.read(3)
	d.quant = int32(r.read(8) + 1)
	d.filtered = true
	return r.err
}

// The documented signed and unsigned interpretations of a transmitted
// coefficient agree for nonnegative fields and when the sign lands at or
// above the top bit of the stored 16-bit tap. Other negative taps need an
// independent PCM reference before their interpretation can be selected.
func (p *losslessPredictor) readInitialTaps(r *bitReader) error {
	count := 1 + r.read(bits.Len(uint(len(p.taps)-1)))
	width := 2 + r.read(bits.Len(uint(p.shift)))
	if r.err != nil {
		return r.err
	}
	if count > len(p.taps) || width > 32 {
		return malformed("invalid Lossless initial CDLMS coefficients")
	}
	for i := range count {
		value := readLosslessSigned(r, width)
		if value < 0 && p.shift < 14 {
			return unsupported("negative Lossless initial CDLMS coefficient at scaling %d", p.shift)
		}
		shift := p.shift + 2 - width
		if shift >= 0 {
			value <<= shift
		} else {
			value >>= -shift
		}
		p.taps[i] = int16(value)
	}
	return r.err
}

func readLosslessSigned(r *bitReader, width int) int32 {
	return (int32(r.read(width)) << (32 - width)) >> (32 - width)
}

func (d *Lossless) decodeResiduals(r *bitReader, coded [8]bool, seekable bool) {
	for ch, plane := range d.tile {
		if !coded[ch] {
			clear(plane)
			continue
		}
		channel := &d.channels[ch]
		if r.read(1) != 0 {
			r.read(bits.Len(uint(len(plane))) - 1)
		}
		i := 0
		if seekable {
			depth := d.format.Encoding.Bits
			channel.mean = uint32(r.read(depth)) << (d.meanShift + 1)
			if d.joint {
				depth++
			}
			plane[0] = readLosslessSigned(r, depth)
			i++
		}
		for ; i < len(plane) && r.err == nil; i++ {
			q := uint32(0)
			for r.read(1) != 0 {
				q++
				if q > 32 {
					r.err = malformed("invalid Lossless Golomb quotient")
					return
				}
			}
			if q == 32 {
				q += uint32(r.read(r.read(5) + 1))
			}
			mean := (channel.mean + 1<<d.meanShift) >> (d.meanShift + 1)
			k := 0
			if mean > 1 {
				k = bits.Len32(mean - 1)
			}
			u := q<<k | uint32(r.read(k))
			channel.mean += u - channel.mean>>d.meanShift
			plane[i] = int32(u>>1) ^ -int32(u&1)
		}
		speed := int32(8)
		if seekable {
			speed = 16
		}
		for i := len(channel.filters) - 1; i >= 0; i-- {
			filter := &channel.filters[i]
			if channel.speed != speed {
				filter.scaleUpdates(speed, d.flags&0x100 != 0)
			}
			filter.apply(plane, d.format.Encoding.Bits, speed)
		}
		channel.speed = speed
	}
}

func newLosslessPredictor(window, shift, taps int) losslessPredictor {
	return losslessPredictor{
		shift: shift, taps: make([]int16, taps), recent: window,
		history: make([]int32, 2*window), update: make([]int32, 2*window),
	}
}

func (p *losslessPredictor) scaleUpdates(speed int32, liveWindow bool) {
	base := 0
	if liveWindow {
		base = p.recent
	}
	for i := base; i < base+len(p.history)/2; i++ {
		if speed == 16 {
			p.update[i] *= 2
		} else {
			p.update[i] /= 2
		}
	}
}

func (p *losslessPredictor) advance(sample int32, update int32) {
	window := len(p.history) / 2
	if p.recent == 0 {
		copy(p.history[window:], p.history[:window])
		copy(p.update[window:], p.update[:window])
		p.recent = window
	}
	p.recent--
	p.history[p.recent], p.update[p.recent] = sample, update
}

func (p *losslessPredictor) apply(plane []int32, depth int, speed int32) {
	order := len(p.taps)
	bias := int32(1 << p.shift >> 1)
	limit := int32(1 << (depth - 1))
	for i, residue := range plane {
		sum, sign := bias, losslessSign(residue)
		for j, coefficient := range p.taps {
			sum += int32(coefficient) * p.history[p.recent+j]
			p.taps[j] += int16(sign * p.update[p.recent+j])
		}
		value := residue + sum>>p.shift
		plane[i] = value
		p.advance(min(max(value, -limit), limit-1), losslessSign(value)*speed)
		p.update[p.recent+order/16] >>= 2
		p.update[p.recent+order/8] >>= 1
		clear(p.update[p.recent+order:])
	}
}

func losslessSign(value int32) int32 {
	if value > 0 {
		return 1
	}
	return value >> 31
}

func (d *Lossless) predictChannels(coded [8]bool) {
	p := &d.multi
	window := len(p.history) / 2
	limit := int32(1 << (d.format.Encoding.Bits - 1))
	bias := int32(1 << p.shift >> 1)
	for frame := range d.tile[0] {
		for ch, plane := range d.tile {
			if !coded[ch] {
				continue
			}
			residue := plane[frame]
			sum, sign := bias, losslessSign(residue)
			for i := range window {
				tap := &p.taps[ch*window+i]
				sum += int32(*tap) * p.history[p.recent+i]
				*tap += int16(sign * p.update[p.recent+i])
			}
			for i, tap := range d.multiCurrent[ch] {
				value := d.tile[i][frame]
				sum += int32(tap) * value
				d.multiCurrent[ch][i] += int16(sign * losslessSign(value))
			}
			plane[frame] = residue + sum>>p.shift
		}
		for ch := len(d.tile) - 1; ch >= 0; ch-- {
			value := d.tile[ch][frame]
			p.advance(min(max(value, -limit), limit-1), losslessSign(value))
		}
	}
}

func (d *Lossless) predictAC() {
	for ch, plane := range d.tile {
		history := &d.channels[ch].acHistory
		for i := range plane {
			sum := int32(0)
			for j, coefficient := range d.ac {
				offset := i - j - 1
				var past int32
				if offset >= 0 {
					past = plane[offset]
				} else {
					past = history[-offset-1]
				}
				sum += int32(coefficient) * past
			}
			plane[i] += sum >> d.acShift
		}
		for j := len(d.ac) - 1; j >= 0; j-- {
			if j < len(plane) {
				history[j] = plane[len(plane)-1-j]
			} else {
				history[j] = history[j-len(plane)]
			}
		}
	}
}
