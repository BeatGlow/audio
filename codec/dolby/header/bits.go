package header

// Bits reads the bits of a syncframe, most significant first. A read
// past the end reads zeros. Over reports this condition.
type Bits struct {
	data     []byte
	Position int // A nonnegative bit offset.
}

// Init starts reading from the first bit of b.
func (r *Bits) Init(b []byte) {
	r.data = b
	r.Position = 0
}

// Read reads n bits, at most 24, as an unsigned number.
func (r *Bits) Read(n int) int {
	if n == 0 {
		return 0
	}
	i := r.Position >> 3
	var w uint32
	if i+4 <= len(r.data) {
		w = uint32(r.data[i])<<24 | uint32(r.data[i+1])<<16 | uint32(r.data[i+2])<<8 | uint32(r.data[i+3])
	} else {
		for k := range 4 {
			w <<= 8
			if i+k < len(r.data) {
				w |= uint32(r.data[i+k])
			}
		}
	}
	w <<= uint(r.Position & 7)
	r.Position += n
	return int(w >> uint(32-n))
}

// Signed reads n bits as a two's complement number.
func (r *Bits) Signed(n int) int {
	return SignExtend(r.Read(n), n)
}

// SignExtend interprets the low n bits as a signed two's complement sample.
func SignExtend(v, n int) int {
	return int(int32(v) << (32 - n) >> (32 - n))
}

// Flag reads a one-bit flag.
func (r *Bits) Flag() bool { return r.Read(1) != 0 }

// Skip advances by n bits.
func (r *Bits) Skip(n int) { r.Position += n }

// Over reports whether the reads went past the end.
func (r *Bits) Over() bool { return r.Position > 8*len(r.data) }
