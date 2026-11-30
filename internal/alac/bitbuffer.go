package alac

import "encoding/binary"

// bitReader reads MSB first. Once a read fails, subsequent reads return zero.
type bitReader struct {
	data []byte
	pos  int
	err  error
}

func (r *bitReader) skip(n int) {
	if n > len(r.data)*8-r.pos {
		r.err = ErrBitstreamOverrun
		return
	}
	r.pos += n
}

func (r *bitReader) read(n int) uint64 {
	if n == 0 || r.err != nil {
		return 0
	}
	if n > len(r.data)*8-r.pos {
		r.err = ErrBitstreamOverrun
		return 0
	}
	return r.readWithinBounds(n)
}

// readWithinBounds is for fixed-width audio whose entire span was checked.
func (r *bitReader) readWithinBounds(n int) uint64 {
	word := r.word()
	r.pos += n
	return word >> (64 - n)
}

// word puts the bits at the cursor in the high end of a register. The last
// bytes are zero-extended for lookahead. Consumers still check the used bits.
func (r *bitReader) word() uint64 {
	data := r.data[r.pos/8:]
	offset := r.pos % 8
	if len(data) >= 8 {
		return binary.BigEndian.Uint64(data) << offset
	}
	return tailWord(data) << offset
}

func tailWord(data []byte) uint64 {
	var word uint64
	for i, b := range data {
		word |= uint64(b) << (56 - i*8)
	}
	return word
}

type bitWriter struct {
	data []byte
	pos  int
}

func (w *bitWriter) write(value uint64, n int) {
	if n == 0 {
		return
	}
	offset := w.pos & 7
	total := offset + n
	word := (value & bitMask(n)) << (64 - total)
	bytes := (total + 7) / 8
	w.pos += n
	if offset != 0 {
		w.data[len(w.data)-1] |= byte(word >> 56)
		word <<= 8
		bytes--
	}

	// Rice codes usually complete at most two bytes. Write them without
	// clearing storage that is fully overwritten by the packed code.
	switch bytes {
	case 0:
	case 1:
		w.data = append(w.data, byte(word>>56))
	case 2:
		w.data = append(w.data, byte(word>>56), byte(word>>48))
	default:
		var packed [8]byte
		binary.BigEndian.PutUint64(packed[:], word)
		w.data = append(w.data, packed[:bytes]...)
	}
}

func bitMask(width int) uint64 { return 1<<width - 1 }

func signed(value uint64, width int) int64 { return int64(value<<(64-width)) >> (64 - width) }
