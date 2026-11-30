// Package dolby decodes AC-3 and single-program E-AC-3 packets to planar PCM.
package dolby

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

// ErrUnsupported identifies a valid feature outside the decoder's capability.
var ErrUnsupported = errors.ErrUnsupported

// Bound the decoded size of a packet before allocating output, including
// when a caller hands us highly compressed data. Each syncframe has at
// most FrameLength samples per channel, so output sizing also fits 32-bit int.
const maxSyncframesPerPacket = 64

const maxProgramChannels = 8

type packetLane struct {
	index     int
	dependent bool
}

// Decoder maintains overlap and dither state for one AC-3 or E-AC-3 track.
// Its output is borrowed until the next Decode call. Use it in one goroutine.
type Decoder struct {
	core     *coreDecoder
	dep      *coreDecoder
	format   audio.Format
	enhanced bool
	mode     int
	lfe      bool
	depMode  int
	depMap   uint16
	lanes    [maxProgramChannels]packetLane
	scratch  [FrameLength * MaxChannels]float32
	samples  []float32
	planes   [maxProgramChannels][]float32
	failed   error
}

// NewDecoder determines the format from the leading program in packet.
// Pass that packet to Decode to obtain its PCM.
func NewDecoder(packet []byte, enhanced bool) (*Decoder, error) {
	h, _, err := readSyncframe(packet, enhanced)
	if err != nil {
		return nil, err
	}
	if h.strmtyp == streamDependent {
		return nil, fmt.Errorf("%w: leading E-AC-3 dependent substream", ErrUnsupported)
	}
	d := &Decoder{
		core:     newCoreDecoder(),
		enhanced: enhanced,
		mode:     h.acmod,
		lfe:      h.lfeon,
		format: audio.Format{
			RateHz: h.rate,
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
	}
	d.setLayout()
	if enhanced && len(packet) > h.size {
		next, _, err := readSyncframe(packet[h.size:], true)
		if err != nil {
			return nil, err
		}
		if next.strmtyp == streamDependent {
			if err := d.setDependentLayout(h, next); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

// PCMFormat reports the sample rate and order of the active speaker planes.
func (d *Decoder) PCMFormat() audio.Format { return d.format.Clone() }

// Decode decodes every syncframe in one packet. A decode error is terminal
// because future packets depend on the overlap and dither state.
func (d *Decoder) Decode(packet []byte) (audio.Buffer[float32], error) {
	if d.failed != nil {
		return nil, d.failed
	}
	frames, err := d.decodePacket(packet)
	if err != nil {
		d.failed = err
		return nil, err
	}
	planes := audio.BufferPlanes(d.planes[:len(d.format.Layout)], d.samples, frames, frames)
	return audio.Buffer[float32](planes), nil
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
		if err := d.checkProgramFrame(h, headers[:count]); err != nil {
			return 0, err
		}
		if err := checkCRC(frame, h.eac3); err != nil {
			return 0, err
		}
		headers[count] = h
		count++
		if h.strmtyp != streamDependent {
			total += h.numblks * BlockLength
		}
		rest = rest[h.size:]
	}
	if d.dep != nil && headers[count-1].strmtyp != streamDependent {
		return 0, fmt.Errorf("E-AC-3 packet ends before its dependent substream: %w", io.ErrUnexpectedEOF)
	}

	channels := len(d.format.Layout)
	if needed := channels * total; needed > cap(d.samples) {
		d.samples = make([]float32, needed)
	} else {
		d.samples = d.samples[:needed]
	}
	offset := 0
	for i := 0; i < count; {
		h := headers[i]
		frames := h.numblks * BlockLength
		var gain *[6]float32
		programBytes := h.size
		i++
		if d.dep != nil {
			// ETSI TS 102 366 section E.2.8.5 applies the dependent stream's
			// dynamic-range words to all channels in this program.
			dep := headers[i]
			if err := d.decodeSubstream(d.dep, dep, packet[programBytes:programBytes+dep.size], nil, total, offset); err != nil {
				return 0, err
			}
			gain = &d.dep.frameGain
			programBytes += dep.size
			i++
		}
		if err := d.decodeSubstream(d.core, h, packet[:h.size], gain, total, offset); err != nil {
			return 0, err
		}
		packet = packet[programBytes:]
		offset += frames
	}
	return total, nil
}

func (d *Decoder) checkProgramFrame(h header, previous []header) error {
	if h.strmtyp == streamDependent {
		if d.dep == nil || len(previous) == 0 || previous[len(previous)-1].strmtyp != streamIndependent ||
			h.rate != d.format.RateHz || h.acmod != d.depMode || h.lfeon || h.chanmap != d.depMap {
			return fmt.Errorf("%w: unexpected E-AC-3 dependent substream", ErrUnsupported)
		}
		if h.numblks != previous[len(previous)-1].numblks {
			return fmt.Errorf("%w: E-AC-3 dependent block count disagrees with its independent substream", ErrFormat)
		}
		return nil
	}
	if h.rate != d.format.RateHz || h.acmod != d.mode || h.lfeon != d.lfe {
		return fmt.Errorf("%w: Dolby PCM format changed", ErrUnsupported)
	}
	if d.dep != nil && (h.strmtyp != streamIndependent || len(previous) > 0 && previous[len(previous)-1].strmtyp != streamDependent) {
		return fmt.Errorf("%w: E-AC-3 program set is missing its dependent substream", ErrFormat)
	}
	return nil
}

func (d *Decoder) decodeSubstream(core *coreDecoder, h header, frame []byte, gain *[6]float32, total, offset int) error {
	core.h = h
	// Reserve the trailing CRC word so a short audio block cannot read it.
	core.r.init(frame[:len(frame)-2])
	core.r.pos = h.end
	defer func() { core.r.b = nil }()
	frames := h.numblks * BlockLength
	if err := core.decodeFrame(d.scratch[:frames*MaxChannels], gain); err != nil {
		return err
	}
	for ch, lane := range d.lanes[:len(d.format.Layout)] {
		if lane.dependent != (h.strmtyp == streamDependent) {
			continue
		}
		plane := d.samples[ch*total+offset : ch*total+offset+frames]
		for i := range plane {
			plane[i] = d.scratch[i*MaxChannels+lane.index]
		}
	}
	return nil
}

// SyncframeSize reads the declared size from the six-byte syncframe prefix.
func SyncframeSize(data []byte) (int, error) {
	if len(data) < 6 {
		return 0, io.ErrUnexpectedEOF
	}
	// Obtain the syncframe size before parsing BSI, so a malformed header
	// cannot consume fields from the next frame in a concatenated packet.
	if int(data[0])<<8|int(data[1]) != syncWord {
		return 0, fmt.Errorf("%w: no syncword", ErrFormat)
	}
	bsid := int(data[5] >> 3)
	var size int
	switch {
	case bsid <= 8:
		fscod, frmsizecod := int(data[4]>>6), int(data[4]&63)
		if fscod == 3 || frmsizecod >= 2*len(bitrates) {
			return 0, fmt.Errorf("%w: invalid AC-3 frame size code", ErrFormat)
		}
		size = 2 * frameWords(fscod, frmsizecod)
	case bsid == 9 || bsid == 10:
		return 0, fmt.Errorf("%w: AC-3 bsid %d", ErrUnsupported, bsid)
	case bsid <= 16:
		size = 2 * ((int(data[2]&7)<<8 | int(data[3])) + 1)
	default:
		return 0, fmt.Errorf("%w: Dolby bsid %d", ErrFormat, bsid)
	}
	if size < 8 {
		return 0, fmt.Errorf("%w: Dolby syncframe of %d bytes", ErrFormat, size)
	}
	return size, nil
}

// IsEnhanced identifies E-AC-3 syntax in a syncframe prefix.
func IsEnhanced(prefix []byte) bool {
	return len(prefix) >= 6 && prefix[0] == 0x0b && prefix[1] == 0x77 &&
		prefix[5]>>3 >= 11 && prefix[5]>>3 <= 16
}

// IsDependent identifies a dependent E-AC-3 syncframe from its prefix.
func IsDependent(prefix []byte) bool {
	return IsEnhanced(prefix) && int(prefix[2]>>6) == streamDependent
}

// SyncframeRate validates a complete syncframe and returns its sample rate.
func SyncframeRate(data []byte) (int, error) {
	h, frame, err := readSyncframe(data, IsEnhanced(data))
	if err != nil {
		return 0, err
	}
	if err := checkCRC(frame, h.eac3); err != nil {
		return 0, err
	}
	return h.rate, nil
}

func readSyncframe(data []byte, enhanced bool) (header, []byte, error) {
	var h header
	size, err := SyncframeSize(data)
	if err != nil {
		return h, nil, err
	}
	if size > len(data) {
		return h, nil, io.ErrUnexpectedEOF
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
	if h.eac3 && h.substreamid != 0 {
		return h, nil, fmt.Errorf("%w: E-AC-3 additional substream", ErrUnsupported)
	}
	return h, frame, nil
}

func (d *Decoder) setLayout() {
	add := func(position audio.Channel, lane int) {
		d.lanes[len(d.format.Layout)] = packetLane{index: lane}
		d.format.Layout = append(d.format.Layout, position)
	}
	if d.mode == ModeMono {
		position := audio.Mono
		if d.lfe {
			position = audio.FrontCenter
		}
		add(position, Center)
	} else {
		add(audio.FrontLeft, Left)
		add(audio.FrontRight, Right)
		if d.mode == Mode30 || d.mode == Mode31 || d.mode == Mode32 {
			add(audio.FrontCenter, Center)
		}
	}
	if d.lfe {
		add(audio.Subwoofer, LFE)
	}
	switch d.mode {
	case Mode21, Mode31:
		add(audio.BackCenter, LeftSurround)
	case Mode22, Mode32:
		add(audio.SideLeft, LeftSurround)
		add(audio.SideRight, RightSurround)
	}
}

// setDependentLayout supports the 5.1 compatibility substream plus a rear
// pair. Annex E Table E2.5 assigns bits 3 and 4 to the side speakers and
// bit 6 to the rear pair, with bit 0 at the most significant end.
func (d *Decoder) setDependentLayout(ind, dep header) error {
	const (
		rearPair      = 0x0200
		replaceSides  = 0x1800
		sideLeftSlot  = 6
		sideRightSlot = 7
		backLeftSlot  = 4
		backRightSlot = 5
	)
	if ind.strmtyp != streamIndependent || ind.acmod != Mode32 || !ind.lfeon || dep.lfeon {
		return fmt.Errorf(
			"%w: E-AC-3 7.1 requires a 5.1 independent substream and a full-bandwidth dependent substream",
			ErrUnsupported,
		)
	}
	if dep.rate != ind.rate || dep.numblks != ind.numblks {
		return fmt.Errorf("%w: E-AC-3 substreams disagree about rate or block count", ErrFormat)
	}
	coded := outputOf[dep.acmod]
	lane := func(index int) packetLane {
		return packetLane{
			index:     coded[index],
			dependent: true,
		}
	}
	switch {
	case dep.chanmap == rearPair && dep.acmod == ModeStereo:
		d.lanes[backLeftSlot], d.lanes[backRightSlot] = lane(0), lane(1)
		d.lanes[sideLeftSlot], d.lanes[sideRightSlot] = packetLane{index: LeftSurround}, packetLane{index: RightSurround}
	case dep.chanmap == replaceSides|rearPair && dep.nfchans == 4:
		d.lanes[sideLeftSlot], d.lanes[sideRightSlot] = lane(0), lane(1)
		d.lanes[backLeftSlot], d.lanes[backRightSlot] = lane(2), lane(3)
	default:
		return fmt.Errorf("%w: E-AC-3 dependent channel map %#04x", ErrUnsupported, dep.chanmap)
	}
	d.format.Layout = append(
		d.format.Layout[:backLeftSlot],
		audio.BackLeft,
		audio.BackRight,
		audio.SideLeft,
		audio.SideRight,
	)
	d.dep, d.depMode, d.depMap = newCoreDecoder(), dep.acmod, dep.chanmap
	return nil
}
