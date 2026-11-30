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
	w.data = append(w.data, make([]byte, (w.pos+n+7)/8-len(w.data))...)
	for n > 0 {
		offset := w.pos % 8
		take := min(8-offset, n)
		n -= take
		w.data[w.pos/8] |= byte((value>>n)&bitMask(take)) << (8 - offset - take)
		w.pos += take
	}
}

func bitMask(width int) uint64 { return 1<<width - 1 }

func signed(value uint64, width int) int64 { return int64(value<<(64-width)) >> (64 - width) }
