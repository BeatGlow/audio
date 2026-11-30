package alac

import "fmt"

// Bound work and memory requested by the cookie. Apple's default is 4096.
const maxFrameLength = 65536

type packetDecoder struct {
	config   PacketConfig
	channels [maxChannels][]int32
	residual [2][]int64
}

func newPacketDecoder(config PacketConfig) (*packetDecoder, error) {
	if !ValidDepth(int(config.BitDepth)) {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, ErrBitDepth, config.BitDepth)
	}
	if config.NumChannels == 0 || config.NumChannels > maxChannels {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, ErrChannels, config.NumChannels)
	}
	if config.FrameLength == 0 || config.FrameLength > maxFrameLength {
		return nil, fmt.Errorf("%w: %w: %d", ErrConfig, ErrFrameLength, config.FrameLength)
	}
	if config.SampleRate == 0 {
		return nil, fmt.Errorf("%w: %w", ErrConfig, ErrSampleRate)
	}

	d := &packetDecoder{config: config}
	for ch := range int(config.NumChannels) {
		d.channels[ch] = make([]int32, config.FrameLength)
	}
	for ch := range d.residual {
		d.residual[ch] = make([]int64, config.FrameLength)
	}
	return d, nil
}

func (d *packetDecoder) decode(packet []byte) (int, error) {
	n, err := d.readPacket(&bitReader{data: packet})
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrDecode, err)
	}
	return n, nil
}

func (d *packetDecoder) readPacket(r *bitReader) (int, error) {
	channels := int(d.config.NumChannels)
	order := streamOrder[channels-1]
	var decoded, frames int
	for r.err == nil {
		kind := r.read(3)
		switch kind {
		case elementEnd:
			if decoded != channels {
				return 0, ErrMissingChannels
			}
			return frames, r.err
		case elementData, elementFill:
			skipAuxiliary(r, kind)
		case elementMono, elementPair, elementLFE:
			count := elementChannels(kind)
			if decoded+count > channels {
				return 0, ErrElementLayout
			}
			var output [2][]int32
			for ch := range count {
				output[ch] = d.channels[order[decoded+ch]]
			}
			n, err := d.readElement(r, output[:count], frames)
			if err != nil {
				return 0, err
			}
			frames, decoded = n, decoded+count
		default:
			return 0, ErrUnsupportedElement
		}
	}
	return 0, r.err
}

func skipAuxiliary(r *bitReader, kind uint64) {
	if kind == elementFill {
		length := int(r.read(4))
		if length == 15 {
			length += int(r.read(8)) - 1
		}
		r.skip(length * 8)
		return
	}
	r.skip(4) // Instance tag.
	align := r.read(1) != 0
	length := int(r.read(8))
	if length == 255 {
		length += int(r.read(8))
	}
	if align {
		r.skip((8 - r.pos%8) % 8)
	}
	r.skip(length * 8)
}

func (d *packetDecoder) readElement(r *bitReader, output [][]int32, expected int) (int, error) {
	r.skip(4) // Instance tag.
	if r.read(12) != 0 {
		return 0, ErrInvalidHeader
	}
	flags := r.read(4)
	hasLength := flags&8 != 0
	lowBytes := int(flags>>1) & 3
	verbatim := flags&1 != 0
	frames := int(d.config.FrameLength)
	if hasLength {
		count := r.read(32)
		if count == 0 || count > uint64(d.config.FrameLength) {
			return 0, ErrSampleOverrun
		}
		frames = int(count)
	}
	if expected != 0 && frames != expected {
		return 0, fmt.Errorf("%w: inconsistent channel lengths", ErrInvalidHeader)
	}

	depth := int(d.config.BitDepth)
	if lowBytes == 3 || (lowBytes != 0 && depth < 24) {
		return 0, ErrInvalidShift
	}
	if !verbatim {
		return frames, d.readCompressed(r, output, frames, lowBytes*8)
	}

	// Verbatim pairs have full-depth samples even when their header
	// declares shifted bytes. Two samples fit in one bit read up to 24 bits.
	if len(output) == 1 {
		depth -= lowBytes * 8
	}
	if frames*len(output)*depth > len(r.data)*8-r.pos {
		return 0, ErrBitstreamOverrun
	}
	if len(output) == 2 && depth <= 24 {
		left, right := output[0][:frames], output[1][:frames]
		for i := range left {
			pair := r.read(depth * 2)
			left[i], right[i] = int32(signed(pair>>depth, depth)), int32(signed(pair, depth))
		}
		return frames, r.err
	}
	for i := range frames {
		for _, plane := range output {
			plane[i] = int32(signed(r.read(depth), depth))
		}
	}
	return frames, r.err
}

func (d *packetDecoder) readCompressed(r *bitReader, output [][]int32, frames, lowWidth int) error {
	depth := int(d.config.BitDepth)
	width := depth - lowWidth + len(output) - 1
	shift, weight := int(r.read(8)), signed(r.read(8), 8)
	if len(output) == 2 && weight != 0 && shift > 31 {
		return ErrInvalidShift
	}
	if d.config.KB == 0 {
		return ErrInvalidHeader
	}
	var filters [2]predictor
	for ch := range output {
		filter := &filters[ch]
		filter.mode = int(r.read(4))
		filter.shift = int(r.read(4))
		filter.riceFactor = uint32(r.read(3))
		filter.order = int(r.read(5))
		for i := range filter.order {
			filter.coefficients[i] = int16(r.read(16))
		}
	}

	lowBits := *r
	r.skip(frames * len(output) * lowWidth)
	if r.err != nil {
		return r.err
	}
	for ch := range output {
		filter := filters[ch]
		residual := d.residual[ch][:frames]
		state := riceState{history: uint32(d.config.MB), factor: uint32(d.config.PB) * filter.riceFactor / 4, limit: int(d.config.KB)}
		if err := readResiduals(r, residual, width, state); err != nil {
			return err
		}
		filter.restore(residual, width)
	}

	for i := range frames {
		values := [2]int64{d.residual[0][i], d.residual[1][i]}
		if len(output) == 2 && weight != 0 {
			values[0], values[1] = unmixPair(values[0], values[1], shift, weight)
		}
		for ch, plane := range output {
			pcm := uint64(values[ch])<<lowWidth | lowBits.read(lowWidth)
			plane[i] = int32(signed(pcm, depth))
		}
	}
	return r.err
}
