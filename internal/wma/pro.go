package wma

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/bits"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/fourier"
)

var errProUnboundedFrame = errors.New("WMA Pro frame has no exact length prefix")

type Pro struct {
	format                                   audio.Format
	align, depth, frame, tileDepth, sizeBits int
	flags                                    uint16
	seq                                      int
	carry                                    carryBits
	first                                    bool
	shapes                                   []proShape
	past, time, output, coefficients         audio.Buffer[float32]
	previous                                 [8]int
	fft                                      []complex128
}

type proShape struct {
	edges    []int
	window   []float32
	rotation []complex128
}

func OpenPro(config []byte) (*Pro, error) {
	le := binary.LittleEndian
	if len(config) < 36 || le.Uint16(config[16:]) < 18 {
		return nil, io.ErrUnexpectedEOF
	}
	rate, align := int(le.Uint32(config[4:])), int(le.Uint16(config[12:]))
	channels, depth := int(le.Uint16(config[2:])), int(le.Uint16(config[18:]))
	flags := le.Uint16(config[32:])
	tileDepth := int(flags >> 3 & 7)
	if le.Uint16(config[34:]) != 0 {
		return nil, unsupported("Pro low-bit-rate extension")
	}
	if channels < 1 || channels > 8 || depth != 16 && depth != 24 || rate <= 0 || rate > 192000 ||
		align < 4 || tileDepth > 5 {
		return nil, unsupported("Pro audio configuration")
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
	if frameBits > 13 || frameBits-tileDepth < 6 {
		return nil, unsupported("Pro subframe size")
	}
	frame := 1 << frameBits
	mask := le.Uint32(config[20:])
	if mask>>18 != 0 {
		mask = 0
	}
	d := &Pro{
		format: audio.Format{RateHz: rate, Layout: audio.LayoutFromMask(channels, mask), Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
		align:  align, depth: depth, frame: frame, tileDepth: tileDepth, sizeBits: bits.Len(uint(align)) + 3, flags: flags,
		seq: -1, first: true, carry: carryBits{limit: 8 << 20},
		shapes: make([]proShape, tileDepth+1), fft: make([]complex128, 2*frame),
		past: make(audio.Buffer[float32], channels), time: make(audio.Buffer[float32], channels),
		output: make(audio.Buffer[float32], channels), coefficients: make(audio.Buffer[float32], channels),
	}
	for c := range channels {
		d.previous[c] = frame
		d.past[c] = make([]float32, frame/2)
		d.time[c] = make([]float32, frame+frame/2)
		d.coefficients[c] = make([]float32, frame)
	}
	for k := range d.shapes {
		length := frame >> k
		shape := &d.shapes[k]
		shape.edges = []int{0}
		for _, frequency := range proBands {
			edge := (length*2*frequency/rate + 2) &^ 3
			if edge > shape.edges[len(shape.edges)-1] {
				shape.edges = append(shape.edges, edge)
			}
			if edge >= length {
				break
			}
		}
		if len(shape.edges) < 2 {
			return nil, unsupported("Pro scale factor bands")
		}
		shape.edges[len(shape.edges)-1] = length
		shape.window = make([]float32, length)
		shape.rotation = make([]complex128, length)
		for j := range length {
			shape.window[j] = float32(math.Sin(math.Pi * (float64(j) + 0.5) / (2 * float64(length))))
			sin, cos := math.Sincos(-math.Pi * float64(j) / (2 * float64(length)))
			shape.rotation[j] = complex(cos, sin)
		}
	}
	return d, nil
}

func (d *Pro) PCMFormat() audio.Format { return d.format.Clone() }

func (d *Pro) Decode(packet []byte, emit func(audio.Buffer[float32]) error) error {
	return d.walkPacket(packet, func(r *bitReader) (bool, bool, error) {
		return d.takeFrame(r, emit)
	})
}

func (d *Pro) walkPacket(packet []byte, takeFrame func(*bitReader) (bool, bool, error)) error {
	if len(packet) != d.align {
		return malformed("Pro packet length %d, expected %d", len(packet), d.align)
	}
	r := packetBits(packet)
	seq := r.read(4)
	r.read(2)
	continued := min(r.read(d.sizeBits), r.end-r.pos)
	if r.err != nil {
		return r.err
	}
	if d.seq >= 0 && seq != (d.seq+1)&15 {
		d.carry.clear()
		d.first = true
		for c := range d.past {
			clear(d.past[c])
			d.previous[c] = d.frame
		}
	}
	d.seq = seq
	if continued == 0 {
		d.carry.clear()
	} else if d.carry.size == 0 {
		r.pos += continued
	} else {
		if err := d.carry.append(&r, continued); err != nil {
			return err
		}
		carry := bitReader{data: d.carry.data, end: d.carry.size}
		_, complete, err := takeFrame(&carry)
		if err != nil {
			return err
		}
		if complete {
			d.carry.clear()
		} else if r.pos < r.end {
			return malformed("incomplete Pro continuation")
		}
	}
	for r.pos < r.end {
		more, complete, err := takeFrame(&r)
		if err != nil {
			return err
		}
		if !complete || !more {
			break
		}
	}
	return d.carry.append(&r, r.end-r.pos)
}

// Pro frame overlap is held for the following frame. At EOF it is lead-out.
func (d *Pro) Drain(func(audio.Buffer[float32]) error) error { return nil }

func (d *Pro) frameReader(r *bitReader) (frame bitReader, declared int, ready bool, err error) {
	frame = *r
	if d.flags&0x40 == 0 {
		return frame, 0, true, nil
	}
	if frame.end-frame.pos <= d.sizeBits {
		return frame, 0, false, nil
	}
	declared = frame.read(d.sizeBits)
	if declared == 0 || declared > r.end-r.pos {
		return frame, declared, false, nil
	}
	if declared > d.align*8 || declared <= d.sizeBits+1 {
		return frame, declared, false, malformed("invalid Pro frame length")
	}
	if declared < d.align*8 {
		frame.end = r.pos + declared - 1
	}
	return frame, declared, true, nil
}

// SkipBlock counts frames using their length and trim fields, keeping the
// packet reservoir. Unbounded frame lengths require a normal decode.
func (d *Pro) SkipBlock(packet []byte) (int, bool) {
	if d.flags&0x40 == 0 {
		return 0, false
	}
	var frames int
	err := d.walkPacket(packet, func(r *bitReader) (bool, bool, error) {
		frame, length, ready, err := d.frameReader(r)
		if err != nil || !ready {
			return false, false, err
		}
		if length == d.align*8 {
			return false, false, errProUnboundedFrame
		}
		_, start, end, err := d.frameHeader(&frame)
		if err != nil {
			return false, false, err
		}
		frame.pos, frame.end = frame.end, frame.end+1
		more := frame.read(1) != 0
		r.pos = frame.pos
		if d.first {
			d.first = false
		} else {
			frames += max(0, d.frame-start-end)
		}
		return more, true, nil
	})
	return frames, err == nil
}

func (d *Pro) takeFrame(r *bitReader, emit func(audio.Buffer[float32]) error) (more, complete bool, err error) {
	frame, declared, ready, err := d.frameReader(r)
	if err != nil || !ready {
		return false, false, err
	}
	previous := d.previous
	for c := range d.past {
		copy(d.time[c], d.past[c])
	}
	start, end, err := d.readFrame(&frame, &previous)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) && (declared == 0 || declared == d.align*8) {
			return false, false, nil
		}
		return false, false, err
	}
	switch declared {
	case 0:
		for frame.err == nil {
			if frame.read(1) != 0 {
				more = true
				break
			}
		}
	case d.align * 8:
		frame.read(1)
		more = frame.read(1) != 0
	default:
		frame.pos = frame.end
		frame.end++
		more = frame.read(1) != 0
	}
	if frame.err != nil {
		return false, false, nil
	}
	r.pos = frame.pos
	d.previous = previous
	for c := range d.past {
		copy(d.past[c], d.time[c][d.frame:])
	}
	if d.first {
		d.first = false
		return more, true, nil
	}
	if start+end >= d.frame {
		return more, true, nil
	}
	for c := range d.output {
		d.output[c] = d.time[c][start : d.frame-end]
	}
	return more, true, emit(d.output)
}

func (d *Pro) tiling(r *bitReader) (tiles [8][]int, err error) {
	channels := len(d.past)
	minLength := d.frame >> d.tileDepth
	uniform := d.tileDepth == 0 || r.read(1) != 0
	atFrontier := channels
	var placed [8]int
	for frontier := 0; frontier < d.frame && r.err == nil; {
		var takes [8]bool
		for c := range channels {
			takes[c] = placed[c] == frontier && (uniform || atFrontier == 1 || frontier == d.frame-minLength || r.read(1) != 0)
		}
		shift := d.tileDepth
		if frontier != d.frame-minLength {
			width := bits.Len(uint(d.tileDepth))
			switch d.tileDepth {
			case 2, 4:
				shift = 0
				if r.read(1) != 0 {
					shift = 1 + r.read(width-1)
				}
			default:
				shift = r.read(width)
			}
		}
		if shift > d.tileDepth {
			return tiles, malformed("invalid Pro subframe length")
		}
		length := d.frame >> shift
		frontier += length
		for c := range channels {
			if takes[c] {
				placed[c] += length
				if placed[c] > d.frame {
					return tiles, malformed("Pro subframe crosses the frame boundary")
				}
				tiles[c] = append(tiles[c], length)
			} else if placed[c] <= frontier {
				if placed[c] < frontier {
					atFrontier = 0
					frontier = placed[c]
				}
				atFrontier++
			}
		}
	}
	return tiles, r.err
}

func (d *Pro) frameHeader(r *bitReader) (tiles [8][]int, start, end int, err error) {
	tiles, err = d.tiling(r)
	if err != nil {
		return tiles, 0, 0, err
	}
	channels := len(d.past)
	if channels > 1 && r.read(1) != 0 && r.read(1) != 0 {
		r.read(4 * channels * channels)
	}
	if d.flags&0x80 != 0 {
		r.read(8)
	}
	if r.read(1) != 0 {
		width := bits.Len(uint(d.frame))
		if r.read(1) != 0 {
			start = r.read(width)
		}
		if r.read(1) != 0 {
			end = r.read(width)
		}
	}
	return tiles, start, end, r.err
}

func (d *Pro) readFrame(r *bitReader, previous *[8]int) (int, int, error) {
	tiles, start, end, err := d.frameHeader(r)
	if err != nil {
		return 0, 0, err
	}
	channels := len(d.past)
	var offset [8]int
	var scale [8]proScale
	for r.err == nil {
		next, length := d.frame, 0
		for c := range channels {
			if offset[c] < next {
				next, length = offset[c], tiles[c][0]
			}
		}
		if length == 0 {
			break
		}
		var group [8]int
		count := 0
		for c := range channels {
			if offset[c] == next && tiles[c][0] == length {
				group[count] = c
				count++
				offset[c] += length
				tiles[c] = tiles[c][1:]
			}
		}
		if err := d.subframe(r, group[:count], next, length, &scale, previous); err != nil {
			return 0, 0, err
		}
	}
	return start, end, r.err
}

func (d *Pro) synthesize(c, offset, length int, shape *proShape, previous *[8]int, coded bool) {
	centre := d.frame/2 + offset
	wave := d.time[c][centre : centre+length]
	if coded {
		input := d.fft[:2*length]
		clear(input[length:])
		for i, value := range d.coefficients[c][:length] {
			input[i] = complex(float64(value), 0) * shape.rotation[i]
		}
		transformed := fourier.FFT(input)
		sin, cos := math.Sincos(-math.Pi / (4 * float64(length)))
		scale := math.Ldexp(2/float64(length), 1-d.depth)
		phase := complex(scale*cos, scale*sin)
		for i := range length {
			wave[length-1-i] = float32(real(transformed[i] * shape.rotation[i] * phase))
		}
	} else {
		clear(wave)
	}
	overlap := min(previous[c], length)
	region := d.time[c][centre-overlap/2 : centre+overlap/2]
	window := d.shapes[bits.Len(uint(d.frame/overlap))-1].window
	for i := range overlap / 2 {
		j := overlap - 1 - i
		a, b := region[i], region[j]
		region[i] = a*window[j] - b*window[i]
		region[j] = a*window[i] + b*window[j]
	}
	previous[c] = length
}
