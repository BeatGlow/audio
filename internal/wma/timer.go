package wma

import (
	"encoding/binary"
	"io"
)

// Timer follows the output position of a WMA version 1 or 2 stream from its
// codec blocks alone, without decoding them. The blocks of the other WMA
// variants cannot be counted without a full decode, so they have no Timer.
//
// A decoder emits one frame of 1<<frameBits samples per decoded frame, one
// frame late, and Drain emits the last one. Frame g, counted from zero, so
// ends the samples from (g-1) to g times the frame size, and a stream of G
// complete frames holds G frames of samples. A superframe with a bit
// reservoir starts several frames, the last of which it passes to the next
// superframe.
type Timer struct {
	size      int64 // Samples per frame.
	align     int
	reservoir bool
	cold      bool
	offset    int // Width of the reservoir offset field in bits.

	started   int64 // Frames that started in the blocks seen.
	completed int64 // Frames that ended in the blocks seen.
	carry     bool  // A frame is open at the end of the last block.
}

// NewTimer returns the Timer of the stream a WAVEFORMATEX describes. It
// returns false when the format has none, and when the decoder rejects the
// format.
func NewTimer(config []byte) (*Timer, bool) {
	if len(config) < 2 {
		return nil, false
	}
	switch binary.LittleEndian.Uint16(config) {
	case 0x0160, 0x0161:
	default:
		return nil, false
	}
	d, err := Open(config)
	if err != nil {
		return nil, false
	}
	return &Timer{
		size:      1 << d.frameBits,
		align:     d.align,
		reservoir: d.flags&usesReservoir != 0,
		offset:    d.offsetBits,
		cold:      d.coldStart(),
	}, true
}

// coldStart reports whether a decoder started at a superframe with a frame
// start produces the same samples as one that decoded everything before it,
// once its first frame has primed the overlap. Noise substitution runs a
// generator whose position depends on every earlier frame, and variable
// block lengths without a reservoir chain the window sizes across frames.
func (d *Decoder) coldStart() bool {
	return d.noiseTop == 0 && (d.flags&usesReservoir != 0 || d.selector == 0)
}

// ColdStart reports whether a decoder for the WAVEFORMATEX can start at a
// block the Timer calls startable and still produce exactly the samples a
// continuous decode produces from the Timer's start position.
func ColdStart(config []byte) bool {
	if len(config) < 2 {
		return false
	}
	switch binary.LittleEndian.Uint16(config) {
	case 0x0160, 0x0161:
		d, err := Open(config)
		return err == nil && d.coldStart()
	}
	return false
}

// Block counts the next codec block. start is the position, in samples, of
// the first sample a decoder started at this block emits, and startable
// reports that the block can begin a decode at all: a block with no frame
// start only continues one.
func (t *Timer) Block(block []byte) (start int64, startable bool, err error) {
	if len(block) != t.align {
		return 0, false, malformed("superframe has %d bytes, expected %d", len(block), t.align)
	}
	start = t.started * t.size
	if !t.reservoir {
		t.started++
		t.completed++
		return start, t.cold, nil
	}
	r := packetBits(block)
	r.Int(4)
	frames := int64(r.Int(4))
	offset := r.Int(t.offset)
	if r.Err != nil || offset > r.End-r.Pos {
		return 0, false, io.ErrUnexpectedEOF
	}
	if frames == 0 {
		if !t.carry {
			return 0, false, malformed("continuation without a preceding superframe")
		}
		return start, false, nil
	}
	if t.carry {
		t.completed++
	}
	t.completed += frames - 1
	t.started += frames
	t.carry = true
	return start, t.cold, nil
}

// Frames returns the samples a decoder emits for the blocks counted so far,
// once Drain has emitted its last frame.
func (t *Timer) Frames() int64 { return t.completed * t.size }
