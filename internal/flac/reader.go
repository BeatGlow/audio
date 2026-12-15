package flac

import (
	"encoding/binary"
	"io"
	"math/bits"

	"github.com/BeatGlow/audio/internal/crc"
)

// Reader buffers a FLAC byte stream and reads fields most significant bit first.
// A Reader is for sequential use by one decoder.
type Reader struct {
	source io.Reader
	input  []byte
	next   int
	end    int
	err    error

	word uint64
	bits uint

	crc16   uint16
	crcFrom int
	inFrame bool
	trusted bool // The frame CRC-16 was verified elsewhere.
}

// NewReaderSize constructs a bit reader with a reusable input buffer.
func NewReaderSize(source io.Reader, size int) *Reader {
	return &Reader{source: source, input: make([]byte, max(1, size))}
}

// Reset discards buffered input and starts reading from source.
func (r *Reader) Reset(source io.Reader) {
	*r = Reader{source: source, input: r.input}
}

// BufferedInput reports bytes read ahead of the decoder, including upstream buffering.
func (r *Reader) BufferedInput() int {
	unused := r.end - r.bytePosition()
	if source, ok := r.source.(interface{ Buffered() int }); ok {
		unused += source.Buffered()
	}
	return unused
}

// bytePosition counts the consumed bytes when aligned, or includes the current
// partial byte otherwise. Frame checksum boundaries are always aligned.
func (r *Reader) bytePosition() int {
	return r.next - int(r.bits/8)
}

func (r *Reader) beginFrame() {
	r.crc16 = 0
	r.crcFrom = r.bytePosition()
	r.inFrame = true
}

func (r *Reader) checkBytes() {
	if !r.inFrame || r.trusted {
		return
	}
	end := r.bytePosition()
	r.crc16 = crc.Update16(r.crc16, r.input[r.crcFrom:end])
	r.crcFrom = end
}

func (r *Reader) refill() error {
	r.checkBytes()
	// Match bufio's limit on empty reads without losing the source's final bytes.
	for range 100 {
		if r.err != nil {
			return r.err
		}
		n, err := r.source.Read(r.input)
		r.err = err
		if n > 0 {
			r.next, r.end = 0, n
			r.crcFrom = 0
			return nil
		}
	}
	if r.err != nil {
		return r.err
	}
	r.err = io.ErrNoProgress
	return r.err
}

// loadWord loads bytes into an empty window. Current input is always consumed
// before reading from the source so a refill can checksum and discard it.
func (r *Reader) loadWord() error {
	if r.next == r.end {
		if err := r.refill(); err != nil {
			return err
		}
	}
	input := r.input[r.next:r.end]
	if len(input) >= 8 {
		r.word = binary.BigEndian.Uint64(input)
		r.bits = 64
		r.next += 8
		return nil
	}

	var word uint64
	for _, value := range input {
		word = word<<8 | uint64(value)
	}
	r.bits = 8 * uint(len(input))
	r.word = word << (64 - r.bits)
	r.next = r.end
	return nil
}

// ReadBits reads up to 64 bits as an unsigned integer.
func (r *Reader) ReadBits(width uint) (uint64, error) {
	if width <= r.bits {
		value := r.word >> (64 - width)
		r.word <<= width
		r.bits -= width
		return value, nil
	}
	return r.readAcrossWords(width)
}

func (r *Reader) readAcrossWords(width uint) (uint64, error) {
	if width > 64 {
		return 0, ErrUnsupported
	}
	value := r.word >> (64 - r.bits)
	width -= r.bits
	r.bits = 0
	for width != 0 {
		if err := r.loadWord(); err != nil {
			return 0, err
		}
		take := min(width, r.bits)
		value = value<<take | r.word>>(64-take)
		r.word <<= take
		r.bits -= take
		width -= take
	}
	return value, nil
}

// ReadSigned reads a two's-complement field of the specified width.
func (r *Reader) ReadSigned(width uint) (int64, error) {
	value, err := r.ReadBits(width)
	if err != nil {
		return 0, err
	}
	shift := 64 - width
	return int64(value<<shift) >> shift, nil
}

// ReadUnary counts the zero bits before the next one bit.
func (r *Reader) ReadUnary() (uint64, error) {
	var count uint64
	for {
		if r.bits == 0 {
			if err := r.loadWord(); err != nil {
				return count, err
			}
		}
		zeros := uint(bits.LeadingZeros64(r.word))
		if zeros < r.bits {
			r.word <<= zeros + 1
			r.bits -= zeros + 1
			return count + uint64(zeros), nil
		}
		count += uint64(r.bits)
		r.bits = 0
	}
}

// readAlignedPCM reads byte-aligned 8-, 16-, 24-, or 32-bit sample batches.
// It returns false when the samples require the general bit reader.
func readAlignedPCM[T frameSample](r *Reader, samples []T, width uint) (bool, error) {
	if len(samples) < 16 || r.bits&7 != 0 || width&7 != 0 || width < 8 || width > 32 {
		return false, nil
	}

	stride := int(width / 8)
	for len(samples) != 0 {
		// The unread part of the word is already in this buffer. Return to the
		// logical byte cursor to read a contiguous span without staging samples.
		r.next = r.bytePosition()
		r.word, r.bits = 0, 0
		count := min(len(samples), (r.end-r.next)/stride)
		if count == 0 {
			// A sample split by a short source read can span two buffers.
			value, err := r.ReadSigned(width)
			if err != nil {
				return true, err
			}
			samples[0] = T(value)
			samples = samples[1:]
			continue
		}

		end := r.next + count*stride
		input := r.input[r.next:end]
		switch width {
		case 8:
			for i, value := range input {
				samples[i] = T(int8(value))
			}
		case 16:
			for i := range count {
				samples[i] = T(int16(binary.BigEndian.Uint16(input)))
				input = input[2:]
			}
		case 24:
			for i := range count {
				samples[i] = T((int32(input[0])<<24 | int32(input[1])<<16 | int32(input[2])<<8) >> 8)
				input = input[3:]
			}
		case 32:
			for i := range count {
				samples[i] = T(int32(binary.BigEndian.Uint32(input)))
				input = input[4:]
			}
		}
		r.next = end
		samples = samples[count:]
	}
	return true, nil
}

// eofSource is the source of a Reader over a byte slice.
type eofSource struct{}

func (eofSource) Read([]byte) (int, error) { return 0, io.EOF }

// ResetBytes starts reading from data without copying it. The Reader reads
// data until it ends and then reports io.EOF. Data must not change while the
// Reader uses it, and the Reader stops using its own buffer.
func (r *Reader) ResetBytes(data []byte) {
	*r = Reader{source: eofSource{}, input: data, end: len(data)}
}

// ResetChecked is ResetBytes for a frame whose CRC-16 the caller has
// verified. Decode then skips the CRC-16; it still checks the header CRC-8.
func (r *Reader) ResetChecked(data []byte) {
	r.ResetBytes(data)
	r.trusted = true
}
