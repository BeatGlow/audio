package alac

import (
	"encoding/binary"
	"math"

	"github.com/BeatGlow/audio/codec/alac/header"
)

const (
	// FramesPerPacket is Apple's recommended default for compatibility.
	FramesPerPacket  = 4096
	initialHistory   = 10
	historyFactor    = 40
	riceLimit        = 14
	encodeRiceFactor = 4
)

// ValidDepth reports whether ALAC defines a signed PCM depth.
func ValidDepth(depth int) bool {
	switch depth {
	case 16, 20, 24, 32:
		return true
	default:
		return false
	}
}

// MagicCookie builds the ALACSpecificConfig used by the MP4 sample entry.
func MagicCookie(depth, channels, rate int, maxPacketSize uint32) []byte {
	cookie := make([]byte, header.ConfigSize)
	binary.BigEndian.PutUint32(cookie, FramesPerPacket)
	cookie[5] = byte(depth)
	cookie[6], cookie[7], cookie[8] = historyFactor, initialHistory, riceLimit
	cookie[9] = byte(channels)
	binary.BigEndian.PutUint16(cookie[10:], 255)
	binary.BigEndian.PutUint32(cookie[12:], maxPacketSize)
	binary.BigEndian.PutUint32(cookie[20:], uint32(rate))
	return cookie
}

// PacketEncoder encodes one packet at a time. It reuses its work buffers and
// packet storage. The caller supplies validated PCM in PCMLayout order.
type PacketEncoder struct {
	packet, compressed, alternate bitWriter
	channel, trial, best          bitWriter
	predictorInput                [2][FramesPerPacket]int64
	residuals                     [FramesPerPacket]int64
}

// Encode returns a borrowed packet for 1 through FramesPerPacket frames.
func (e *PacketEncoder) Encode(pcm [][]int32, depth int) []byte {
	e.packet.reset()
	var instances [8]uint64
	channels := len(pcm)
	order := streamOrder[channels-1]
	next := 0
	for _, kind := range packetElements[channels-1] {
		count := elementChannels(uint64(kind))
		var planes [2][]int32
		for ch := range count {
			planes[ch] = pcm[order[next+ch]]
		}
		e.writeElement(planes[:count], depth, uint64(kind), instances[kind])
		next += count
		instances[kind]++
	}
	e.packet.write(elementEnd, 3)
	return e.packet.data
}

func (e *PacketEncoder) writeElement(planes [][]int32, depth int, kind, instance uint64) {
	frames := len(planes[0])
	e.packet.write(kind, 3)
	e.packet.write(instance, 4)
	e.packet.write(0, 12)
	if frames == FramesPerPacket {
		e.packet.write(0, 1)
	} else {
		e.packet.write(1, 1)
	}

	// Preserve the least predictable low bits directly for high-depth PCM.
	lowWidth := 0
	if depth >= 24 {
		lowWidth = 8
	}
	if frames > 1 {
		e.writeCompressed(&e.compressed, planes, depth, lowWidth, false)
		if len(planes) == 2 {
			e.writeCompressed(&e.alternate, planes, depth, lowWidth, true)
			if e.alternate.pos < e.compressed.pos {
				e.compressed, e.alternate = e.alternate, e.compressed
			}
		}
		if e.compressed.pos < frames*len(planes)*depth {
			e.writeElementLength(frames, lowWidth, false)
			e.packet.appendBits(&e.compressed)
			return
		}
	}

	// Verbatim stereo carries full-width PCM. Mark one shifted byte for 32-bit
	// pairs so readers that validate the coded width before the verbatim flag
	// see a width within their 32-bit limit.
	lowWidth = 0
	if depth == 32 && len(planes) == 2 {
		lowWidth = 8
	}
	e.writeElementLength(frames, lowWidth, true)
	for i := range frames {
		for _, plane := range planes {
			e.packet.write(uint64(plane[i]), depth)
		}
	}
}

func (e *PacketEncoder) writeElementLength(frames, lowWidth int, verbatim bool) {
	e.packet.write(uint64(lowWidth/8), 2)
	var escape uint64
	if verbatim {
		escape = 1
	}
	e.packet.write(escape, 1)
	if frames != FramesPerPacket {
		e.packet.write(uint64(frames), 32)
	}
}

func (e *PacketEncoder) writeCompressed(dst *bitWriter, planes [][]int32, depth, lowWidth int, midSide bool) {
	dst.reset()
	frames := len(planes[0])
	width := depth - lowWidth + len(planes) - 1
	for ch, plane := range planes {
		for i, sample := range plane {
			e.predictorInput[ch][i] = int64(sample >> lowWidth)
		}
	}
	if midSide {
		dst.write(1, 8) // Matrix shift.
		dst.write(1, 8) // Matrix weight.
		left, right := e.predictorInput[0][:frames], e.predictorInput[1][:frames]
		for i := range left {
			side := left[i] - right[i]
			left[i], right[i] = right[i]+(side>>1), side
		}
	} else {
		dst.write(0, 16)
	}

	var headers [2]predictor
	for ch := range planes {
		dstBits := &e.channel
		if ch == 0 {
			dstBits = &e.best
		}
		headers[ch] = e.choosePredictor(dstBits, e.predictorInput[ch][:frames], width)
	}
	for _, p := range headers[:len(planes)] {
		dst.write(uint64(p.shift), 8) // The high nibble is prediction mode zero.
		dst.write(encodeRiceFactor, 3)
		dst.write(uint64(p.order), 5)
		for _, coefficient := range p.coefficients[:p.order] {
			dst.write(uint64(coefficient), 16)
		}
	}
	if lowWidth != 0 {
		for i := range frames {
			for _, plane := range planes {
				dst.write(uint64(plane[i]), lowWidth)
			}
		}
	}
	dst.appendBits(&e.best)
	if len(planes) == 2 {
		dst.appendBits(&e.channel)
	}
}

func (e *PacketEncoder) choosePredictor(dst *bitWriter, input []int64, width int) predictor {
	const secondOrderShift = 8
	candidates := [...]predictor{
		{shift: 1},
		{shift: secondOrderShift, order: 2, coefficients: [deltaOrder]int16{2 << secondOrderShift, -1 << secondOrderShift}},
		{shift: secondOrderShift, order: 4, coefficients: [deltaOrder]int16{1024, -1536, 1024, -256}},
		{shift: 1, order: deltaOrder},
	}
	state := riceState{history: initialHistory, factor: historyFactor, limit: riceLimit}
	residuals := e.residuals[:len(input)]
	p := candidates[0]
	dst.reset()
	writeResiduals(dst, input, width, math.MaxInt, state)
	for _, trial := range candidates[1:] {
		// Every further code adds bits. Stop once this trial cannot beat
		// the current result, including the cost of its coefficients.
		budget := dst.pos + (p.order-trial.order)*16
		if len(input) <= trial.order || budget <= 0 {
			continue
		}
		e.trial.reset()
		trial.subtract(input, residuals, width)
		writeResiduals(&e.trial, residuals, width, budget, state)
		if e.trial.pos < budget {
			*dst, e.trial = e.trial, *dst
			p = trial
		}
	}
	return p
}

func (w *bitWriter) reset() {
	w.data = w.data[:0]
	w.pos = 0
}

func (w *bitWriter) appendBits(src *bitWriter) {
	full := src.data[:src.pos/8]
	offset := w.pos % 8
	if offset == 0 {
		w.data = append(w.data, full...)
	} else {
		// A byte keeps the same bit offset throughout this copy. Carry the
		// spill directly into the next byte without re-entering write.
		start := len(w.data) - 1
		w.data = append(w.data, make([]byte, len(full))...)
		dst := w.data[start:]
		carry := dst[0]
		for i, b := range full {
			dst[i] = carry | b>>offset
			carry = b << (8 - offset)
		}
		dst[len(full)] = carry
	}
	w.pos += len(full) * 8
	if tail := src.pos % 8; tail != 0 {
		w.write(uint64(src.data[src.pos/8]>>(8-tail)), tail)
	}
}
