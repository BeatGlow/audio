// Package dolby decodes AC-3 and single-program E-AC-3 packets to planar PCM.
package dolby

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

// ErrUnsupported identifies a valid feature outside the decoder's capability.
var ErrUnsupported = errors.ErrUnsupported

// Bound the decoded size of a packet before allocating output, including
// when a caller hands us highly compressed data. Each syncframe has at
// most FrameLength samples per channel, so output sizing also fits 32-bit int.
const maxSyncframesPerPacket = 64

// Decoder maintains overlap and dither state for one AC-3 or E-AC-3 track.
// Its output is borrowed until the next Decode call. Use it in one goroutine.
type Decoder struct {
	core     *coreDecoder
	format   pcmformat.Format
	enhanced bool
	mode     int
	lfe      bool
	lanes    [MaxChannels]int
	scratch  [FrameLength * MaxChannels]float32
	samples  []float32
	planes   [MaxChannels][]float32
	failed   error
}

// NewDecoder determines the format from the leading syncframe in packet.
// Pass that packet to Decode to obtain its PCM.
func NewDecoder(packet []byte, enhanced bool) (*Decoder, error) {
	h, _, err := readSyncframe(packet, enhanced)
	if err != nil {
		return nil, err
	}
	d := &Decoder{
		core: newCoreDecoder(), enhanced: enhanced, mode: h.acmod, lfe: h.lfeon,
		format: pcmformat.Format{RateHz: h.rate, Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32}},
	}
	d.setLayout()
	return d, nil
}

// PCMFormat reports the sample rate and order of the active speaker planes.
func (d *Decoder) PCMFormat() pcmformat.Format { return d.format.Clone() }

// Decode decodes every syncframe in one packet. A decode error is terminal
// because future packets depend on the overlap and dither state.
func (d *Decoder) Decode(packet []byte) (codecpcm.Block, error) {
	if d.failed != nil {
		return codecpcm.Block{}, d.failed
	}
	frames, err := d.decodePacket(packet)
	if err != nil {
		d.failed = err
		return codecpcm.Block{}, err
	}
	planes := codecpcm.Planes(d.planes[:len(d.format.Layout)], d.samples, frames, frames)
	return codecpcm.Block{Float32: planes}, nil
}

func (d *Decoder) decodePacket(packet []byte) (int, error) {
	if len(packet) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	var headers [maxSyncframesPerPacket]header
	total, count := 0, 0
	for rest := packet; len(rest) != 0; {
		if count == len(headers) {
			return 0, fmt.Errorf("%w: Dolby packet exceeds %d syncframes", ErrUnsupported, len(headers))
		}
		h, frame, err := readSyncframe(rest, d.enhanced)
		if err != nil {
			return 0, err
		}
		if h.rate != d.format.RateHz || h.acmod != d.mode || h.lfeon != d.lfe {
			return 0, fmt.Errorf("%w: Dolby PCM format changed", ErrUnsupported)
		}
		if err := checkCRC(frame, h.eac3); err != nil {
			return 0, err
		}
		headers[count] = h
		count++
		total += h.numblks * BlockLength
		rest = rest[h.size:]
	}

	channels := len(d.format.Layout)
	if needed := channels * total; needed > cap(d.samples) {
		d.samples = make([]float32, needed)
	} else {
		d.samples = d.samples[:needed]
	}
	offset := 0
	for _, h := range headers[:count] {
		frame := packet[:h.size]
		d.core.h = h
		// Reserve the trailing CRC word so a short audio block cannot read it.
		d.core.r.init(frame[:len(frame)-2])
		d.core.r.pos = h.end
		frames := h.numblks * BlockLength
		err := d.core.decodeFrame(d.scratch[:frames*MaxChannels])
		d.core.r.b = nil
		if err != nil {
			return 0, err
		}
		for ch, lane := range d.lanes[:channels] {
			plane := d.samples[ch*total+offset : ch*total+offset+frames]
			for i := range plane {
				plane[i] = d.scratch[i*MaxChannels+lane]
			}
		}
		packet = packet[h.size:]
		offset += frames
	}
	return total, nil
}

func readSyncframe(data []byte, enhanced bool) (header, []byte, error) {
	var h header
	if len(data) < 6 {
		return h, nil, io.ErrUnexpectedEOF
	}
	// Obtain the syncframe size before parsing BSI, so a malformed header
	// cannot consume fields from the next frame in a concatenated packet.
	if int(data[0])<<8|int(data[1]) != syncWord {
		return h, nil, fmt.Errorf("%w: no syncword", ErrFormat)
	}
	bsid := int(data[5] >> 3)
	var size int
	switch {
	case bsid <= 8:
		fscod, frmsizecod := int(data[4]>>6), int(data[4]&63)
		if fscod == 3 || frmsizecod >= 2*len(bitrates) {
			return h, nil, fmt.Errorf("%w: invalid AC-3 frame size code", ErrFormat)
		}
		size = 2 * frameWords(fscod, frmsizecod)
	case bsid == 9 || bsid == 10:
		return h, nil, fmt.Errorf("%w: AC-3 bsid %d", ErrUnsupported, bsid)
	case bsid <= 16:
		size = 2 * ((int(data[2]&7)<<8 | int(data[3])) + 1)
	default:
		return h, nil, fmt.Errorf("%w: Dolby bsid %d", ErrFormat, bsid)
	}
	if size > len(data) {
		return h, nil, io.ErrUnexpectedEOF
	}
	if size < 8 {
		return h, nil, fmt.Errorf("%w: Dolby syncframe of %d bytes", ErrFormat, size)
	}
	frame := data[:size]
	var bits bitReader
	bits.init(frame[:size-2])
	if err := h.parse(&bits); err != nil {
		return h, nil, err
	}
	if h.eac3 != enhanced {
		return h, nil, fmt.Errorf("%w: Dolby syncframe codec disagrees with the track", ErrFormat)
	}
	if h.eac3 && (h.strmtyp == streamDependent || h.substreamid != 0) {
		return h, nil, fmt.Errorf("%w: E-AC-3 dependent or additional program substream", ErrUnsupported)
	}
	return h, frame, nil
}

func (d *Decoder) setLayout() {
	add := func(position pcmformat.Channel, lane int) {
		d.lanes[len(d.format.Layout)] = lane
		d.format.Layout = append(d.format.Layout, position)
	}
	if d.mode == ModeMono {
		position := pcmformat.Mono
		if d.lfe {
			position = pcmformat.FrontCenter
		}
		add(position, Center)
	} else {
		add(pcmformat.FrontLeft, Left)
		add(pcmformat.FrontRight, Right)
		if d.mode == Mode30 || d.mode == Mode31 || d.mode == Mode32 {
			add(pcmformat.FrontCenter, Center)
		}
	}
	if d.lfe {
		add(pcmformat.LFE, LFE)
	}
	switch d.mode {
	case Mode21, Mode31:
		add(pcmformat.BackCenter, LeftSurround)
	case Mode22, Mode32:
		add(pcmformat.SideLeft, LeftSurround)
		add(pcmformat.SideRight, RightSurround)
	}
}
