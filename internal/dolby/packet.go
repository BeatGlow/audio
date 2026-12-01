// Package dolby decodes AC-3 and single-program E-AC-3 packets to planar PCM.
package dolby

import (
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/header"
)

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
	h, _, err := header.ParseSyncframe(packet, enhanced)
	if err != nil {
		return nil, err
	}
	if h.StreamType == header.StreamDependent {
		return nil, fmt.Errorf("%w: leading E-AC-3 dependent substream", header.ErrUnsupported)
	}
	d := &Decoder{
		core:     newCoreDecoder(),
		enhanced: enhanced,
		mode:     h.Mode,
		lfe:      h.LFE,
		format: audio.Format{
			RateHz: h.RateHz,
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
	}
	d.setLayout()
	if enhanced && len(packet) > h.Size {
		next, _, err := header.ParseSyncframe(packet[h.Size:], true)
		if err != nil {
			return nil, err
		}
		if next.StreamType == header.StreamDependent {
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
	var headers [maxSyncframesPerPacket]header.Frame
	total, count := 0, 0
	for rest := packet; len(rest) != 0; {
		if count == len(headers) {
			return 0, fmt.Errorf("%w: Dolby packet exceeds %d syncframes", header.ErrUnsupported, len(headers))
		}
		h, frame, err := header.ParseSyncframe(rest, d.enhanced)
		if err != nil {
			return 0, err
		}
		if err := d.checkProgramFrame(h, headers[:count]); err != nil {
			return 0, err
		}
		if err := header.CheckCRC(frame, h.Enhanced); err != nil {
			return 0, err
		}
		headers[count] = h
		count++
		if h.StreamType != header.StreamDependent {
			total += h.Blocks * BlockLength
		}
		rest = rest[h.Size:]
	}
	if d.dep != nil && headers[count-1].StreamType != header.StreamDependent {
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
		frames := h.Blocks * BlockLength
		var gain *[6]float32
		programBytes := h.Size
		i++
		if d.dep != nil {
			// ETSI TS 102 366 section E.2.8.5 applies the dependent stream's
			// dynamic-range words to all channels in this program.
			dep := headers[i]
			if err := d.decodeSubstream(d.dep, dep, packet[programBytes:programBytes+dep.Size], nil, total, offset); err != nil {
				return 0, err
			}
			gain = &d.dep.frameGain
			programBytes += dep.Size
			i++
		}
		if err := d.decodeSubstream(d.core, h, packet[:h.Size], gain, total, offset); err != nil {
			return 0, err
		}
		packet = packet[programBytes:]
		offset += frames
	}
	return total, nil
}

func (d *Decoder) checkProgramFrame(h header.Frame, previous []header.Frame) error {
	if h.StreamType == header.StreamDependent {
		if d.dep == nil || len(previous) == 0 || previous[len(previous)-1].StreamType != header.StreamIndependent ||
			h.RateHz != d.format.RateHz || h.Mode != d.depMode || h.LFE || h.ChannelMap != d.depMap {
			return fmt.Errorf("%w: unexpected E-AC-3 dependent substream", header.ErrUnsupported)
		}
		if h.Blocks != previous[len(previous)-1].Blocks {
			return fmt.Errorf("%w: E-AC-3 dependent block count disagrees with its independent substream", header.ErrFormat)
		}
		return nil
	}
	if h.RateHz != d.format.RateHz || h.Mode != d.mode || h.LFE != d.lfe {
		return fmt.Errorf("%w: Dolby PCM format changed", header.ErrUnsupported)
	}
	if d.dep != nil && (h.StreamType != header.StreamIndependent || len(previous) > 0 && previous[len(previous)-1].StreamType != header.StreamDependent) {
		return fmt.Errorf("%w: E-AC-3 program set is missing its dependent substream", header.ErrFormat)
	}
	return nil
}

func (d *Decoder) decodeSubstream(core *coreDecoder, h header.Frame, frame []byte, gain *[6]float32, total, offset int) error {
	core.h = h
	// Reserve the trailing CRC word so a short audio block cannot read it.
	core.r.Init(frame[:len(frame)-2])
	core.r.Position = h.EndBit
	defer func() { core.r.Init(nil) }()
	frames := h.Blocks * BlockLength
	if err := core.decodeFrame(d.scratch[:frames*MaxChannels], gain); err != nil {
		return err
	}
	for ch, lane := range d.lanes[:len(d.format.Layout)] {
		if lane.dependent != (h.StreamType == header.StreamDependent) {
			continue
		}
		plane := d.samples[ch*total+offset : ch*total+offset+frames]
		for i := range plane {
			plane[i] = d.scratch[i*MaxChannels+lane.index]
		}
	}
	return nil
}

func (d *Decoder) setLayout() {
	add := func(position audio.Channel, lane int) {
		d.lanes[len(d.format.Layout)] = packetLane{index: lane}
		d.format.Layout = append(d.format.Layout, position)
	}
	if d.mode == header.ModeMono {
		position := audio.Mono
		if d.lfe {
			position = audio.FrontCenter
		}
		add(position, Center)
	} else {
		add(audio.FrontLeft, Left)
		add(audio.FrontRight, Right)
		if d.mode == header.Mode30 || d.mode == header.Mode31 || d.mode == header.Mode32 {
			add(audio.FrontCenter, Center)
		}
	}
	if d.lfe {
		add(audio.Subwoofer, LFE)
	}
	switch d.mode {
	case header.Mode21, header.Mode31:
		add(audio.BackCenter, LeftSurround)
	case header.Mode22, header.Mode32:
		add(audio.SideLeft, LeftSurround)
		add(audio.SideRight, RightSurround)
	}
}

// setDependentLayout supports the 5.1 compatibility substream plus a rear
// pair. Annex E Table E2.5 assigns bits 3 and 4 to the side speakers and
// bit 6 to the rear pair, with bit 0 at the most significant end.
func (d *Decoder) setDependentLayout(ind, dep header.Frame) error {
	const (
		rearPair      = 0x0200
		replaceSides  = 0x1800
		sideLeftSlot  = 6
		sideRightSlot = 7
		backLeftSlot  = 4
		backRightSlot = 5
	)
	if ind.StreamType != header.StreamIndependent || ind.Mode != header.Mode32 || !ind.LFE || dep.LFE {
		return fmt.Errorf(
			"%w: E-AC-3 7.1 requires a 5.1 independent substream and a full-bandwidth dependent substream",
			header.ErrUnsupported,
		)
	}
	if dep.RateHz != ind.RateHz || dep.Blocks != ind.Blocks {
		return fmt.Errorf("%w: E-AC-3 substreams disagree about rate or block count", header.ErrFormat)
	}
	coded := outputOf[dep.Mode]
	lane := func(index int) packetLane {
		return packetLane{
			index:     coded[index],
			dependent: true,
		}
	}
	switch {
	case dep.ChannelMap == rearPair && dep.Mode == header.ModeStereo:
		d.lanes[backLeftSlot], d.lanes[backRightSlot] = lane(0), lane(1)
		d.lanes[sideLeftSlot], d.lanes[sideRightSlot] = packetLane{index: LeftSurround}, packetLane{index: RightSurround}
	case dep.ChannelMap == replaceSides|rearPair && dep.FullChannels == 4:
		d.lanes[sideLeftSlot], d.lanes[sideRightSlot] = lane(0), lane(1)
		d.lanes[backLeftSlot], d.lanes[backRightSlot] = lane(2), lane(3)
	default:
		return fmt.Errorf("%w: E-AC-3 dependent channel map %#04x", header.ErrUnsupported, dep.ChannelMap)
	}
	d.format.Layout = append(
		d.format.Layout[:backLeftSlot],
		audio.BackLeft,
		audio.BackRight,
		audio.SideLeft,
		audio.SideRight,
	)
	d.dep, d.depMode, d.depMap = newCoreDecoder(), dep.Mode, dep.ChannelMap
	return nil
}
