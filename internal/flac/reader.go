package flac

import (
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
)

// minReadBlock is the smallest block NewReaderSize allows. readMore compacts an
// unconsumed tail of up to 8 bytes to the front of the buffer before it reads, so
// a block must be larger than that for a refill to make progress; 16 is also
// bufio's minimum.
const minReadBlock = 16

// maxEmptyReads bounds consecutive (0, nil) reads from a pathological source, the
// same guard bufio.Reader applies, so readMore cannot spin forever.
const maxEmptyReads = 100

// Reader reads bits MSB-first from an underlying byte source, the bit order FLAC
// uses. Bytes are pulled into an owned block and shifted into a 64-bit
// accumulator, so there is no
// per-byte interface dispatch. A tap, if set, receives every fully consumed source
// byte in order, which the frame decoder uses to feed CRC hashers.
//
// Bit layout is LEFT-ALIGNED, MSB-first: the nbits valid bits occupy the TOP
// nbits positions of acc (bits [64-nbits, 63]); all lower bits are zero. This
// makes acc>>(64-n) a mask-free extractor and bits.LeadingZeros64(acc) a correct
// zero-run scan.
type Reader struct {
	src    io.Reader // raw source; the Reader owns all buffering
	buf    []byte    // owned read block; buf[:w] are valid bytes read from src
	r      int       // load cursor: count of buf bytes already shifted into acc
	w      int       // valid-byte count in buf (buf[:w] valid)
	acc    uint64    // bit accumulator, left-aligned: next bit to serve is bit 63
	nbits  uint      // number of valid bits currently in acc, 0..64
	tap    ByteTap
	rtap   ByteRangeTap // set when tap also folds byte ranges in bulk; drives deferred mode
	tapCur int          // buf index of the next byte to hand to tap (consumption cursor)
	err    error        // sticky; once set, stays set
}

// NewReaderSize makes a Reader with an owned buffer of at least size bytes.
func NewReaderSize(r io.Reader, size int) *Reader {
	return &Reader{
		src: r,
		buf: make([]byte, max(size, minReadBlock)),
	}
}

// Reset empties the buffer and starts reading from src without reallocating.
func (r *Reader) Reset(src io.Reader) {
	*r = Reader{
		src: src,
		buf: r.buf,
	}
}

// ByteTap receives every fully consumed source byte while installed. It is the
// non-closure form of the tap: the frame decoder installs a reusable tap whose
// state lives on the (heap-resident) reused frame, so decoding a frame allocates
// no per-frame tap closure.
type ByteTap interface{ TapByte(b byte) }

// ByteRangeTap folds a whole run of consumed bytes at once. A tap that also
// implements it can be switched to deferred bulk mode (SwitchTapToDeferred), in
// which the hot read path does no per-byte tap work and consumed runs are handed
// over in bulk at buffer-refill boundaries (readMore) and on demand (FlushTap).
// The frame decoder uses this to fold the frame CRC-16 over large runs in bulk
// instead of one byte at a time.
//
// p aliases the Reader's internal buffer and is valid only for the duration of the
// call: readMore reuses and compacts that buffer, so an implementation that needs to
// retain the bytes must copy them. The frame CRC tap folds them immediately.
type ByteRangeTap interface{ TapBytes(p []byte) }

// SetTapper registers t to be called with every fully consumed source byte. It
// reseats the consumption cursor so only bytes consumed WHILE t is installed are
// tapped. If t also implements ByteRangeTap it may later be switched to deferred
// bulk mode with SwitchTapToDeferred. Pass nil to clear the tap.
func (r *Reader) SetTapper(t ByteTap) {
	if t != nil {
		r.tapCur = r.consumedBytes() // next byte to be consumed
	}
	r.tap = t
	r.rtap, _ = t.(ByteRangeTap) // nil interface asserts to (nil, false)
}

// SwitchTapToDeferred puts the installed range-capable tap into deferred bulk mode:
// it stops the per-byte hot-path emit (by clearing the ByteTap gate) while keeping
// the ByteRangeTap, so consumed runs are folded in bulk at readMore and FlushTap
// instead of one byte at a time. The caller invokes it at a byte boundary where the
// tap has already seen every consumed byte (tapCur == consumedBytes), so no byte is
// skipped across the switch. It is a no-op if the current tap is not range-capable.
func (r *Reader) SwitchTapToDeferred() {
	if r.rtap != nil {
		r.tap = nil
	}
}

// FlushTap hands the range tap every byte consumed since the last flush (the run
// buf[tapCur:consumedBytes]). It is used in deferred mode to sweep up the final run
// of a frame before a value that must be excluded from the tap is read. It is a
// no-op when no range tap is installed or nothing new has been consumed.
func (r *Reader) FlushTap() {
	if r.rtap == nil {
		return
	}
	if fc := r.consumedBytes(); fc > r.tapCur {
		r.rtap.TapBytes(r.buf[r.tapCur:fc])
		r.tapCur = fc
	}
}

// ByteAligned reports whether the next bit starts a fresh byte. The accumulator
// can hold several whole buffered bytes, so alignment is nbits&7==0, not nbits==0.
func (r *Reader) ByteAligned() bool { return r.nbits&7 == 0 }

// consumedBytes returns the number of fully-consumed source bytes in the current
// buf coordinates. It is a cheap, inlinable helper the hot read paths use as a
// gate before calling emitTaps, and readMore/SetTap use for cursor math.
func (r *Reader) consumedBytes() int { return (r.r*8 - int(r.nbits)) >> 3 }

// BufferedInput reports unread bytes held here and in the upstream byte buffer.
func (r *Reader) BufferedInput() int {
	pending := r.w - r.consumedBytes()
	if buffered, ok := r.src.(interface{ Buffered() int }); ok {
		pending += buffered.Buffered()
	}
	return pending
}

// takeSamples consumes whole byte-aligned samples already in the buffer.
// It runs in the frame body with deferred CRC, so the next flush includes the
// consumed range. The slice expires on the next read or refill.
func (r *Reader) takeSamples(count, width int) []byte {
	start := r.consumedBytes()
	n := min(count, (r.w-start)/width) * width
	if n == 0 {
		return nil
	}
	end := start + n
	if end >= r.r {
		r.r, r.acc, r.nbits = end, 0, 0
	} else {
		r.acc <<= n * 8
		r.nbits -= uint(n * 8)
	}
	return r.buf[start:end]
}

// readMore moves bytes from src into buf. It is called only when buf has no
// loadable bytes left (r == w). It first compacts buf by dropping the
// fully-consumed prefix, then reads one block.
func (r *Reader) readMore() {
	if r.err != nil {
		return
	}
	// Compact: drop fully-consumed bytes, keep the small unconsumed tail. Every
	// fully-consumed byte must be recorded before it is discarded, so flush the pending
	// run first (same operation FlushTap performs at frame end). In per-byte mode the
	// prior op already ran emitTaps, so tapCur is current and FlushTap is a no-op; in
	// deferred mode it hands the range tap the whole consumed run before compaction
	// drops it.
	r.FlushTap()
	fc := r.consumedBytes()
	if fc > 0 {
		n := copy(r.buf, r.buf[fc:r.w]) // tail length is ceil(nbits/8) <= 8 bytes
		r.w = n
		r.r -= fc
		r.tapCur -= fc
		if r.tapCur < 0 {
			r.tapCur = 0
		}
	}
	// Read one block; loop until we get >0 bytes or a real end/error. Bound the
	// consecutive empty (0, nil) reads, as bufio does, so a pathological io.Reader
	// that never returns data or an error cannot spin forever.
	for empties := 0; r.w < len(r.buf); {
		n, err := r.src.Read(r.buf[r.w:])
		r.w += n
		if err != nil {
			r.err = err
			return
		}
		if n > 0 {
			return
		}
		empties++
		if empties >= maxEmptyReads {
			r.err = io.ErrNoProgress
			return
		}
	}
}

// fill tops up acc from buf as far as possible.
func (r *Reader) fill() {
	for r.nbits <= 56 {
		if r.r >= r.w {
			r.readMore()
			if r.r >= r.w {
				return // EOF/error: serve whatever is in acc
			}
		}
		if r.w-r.r >= 8 {
			// Keep any existing high bits and load only the whole bytes
			// that fit. The next partial byte stays in the source buffer.
			space := 64 - r.nbits
			count := space / 8
			word := binary.BigEndian.Uint64(r.buf[r.r:])
			r.acc |= (word >> r.nbits) & (^uint64(0) << (space % 8))
			r.r += int(count)
			r.nbits += count * 8
			return
		}
		r.acc |= uint64(r.buf[r.r]) << (56 - r.nbits) // slot just below the valid region
		r.r++
		r.nbits += 8
	}
}

// emitTaps hands buf[tapCur:fc] to the tap, in order, advancing tapCur. Callers
// gate it inline (fc > tapCur, via consumedBytes) so the common no-byte-completed
// case stays a cheap comparison and never pays a call; this keeps emitTaps small
// enough to inline and off the per-sample hot path.
func (r *Reader) emitTaps(fc int) {
	for r.tapCur < fc {
		r.tap.TapByte(r.buf[r.tapCur])
		r.tapCur++
	}
}

// ReadBits reads n bits (0..64) MSB-first and returns them right-aligned.
func (r *Reader) ReadBits(n uint) (uint64, error) {
	if n <= r.nbits { // fast path; also handles n==0
		v := r.acc >> (64 - n) // n==0 -> shift by 64 -> 0
		r.acc <<= n            // n==64 -> 0; vacated low bits become 0 (keeps left-alignment)
		r.nbits -= n
		if r.tap != nil {
			if fc := r.consumedBytes(); fc > r.tapCur {
				r.emitTaps(fc)
			}
		}
		return v, nil
	}
	return r.readBitsSlow(n)
}

func (r *Reader) readBitsSlow(n uint) (uint64, error) {
	r.fill()
	if n <= r.nbits { // now serviceable
		v := r.acc >> (64 - n)
		r.acc <<= n
		r.nbits -= n
		if r.tap != nil {
			if fc := r.consumedBytes(); fc > r.tapCur {
				r.emitTaps(fc)
			}
		}
		return v, nil
	}
	// nbits < n after filling. Two distinct cases, separated by whether more data
	// exists (r.err == nil) or the stream ended (r.err != nil).
	if r.err == nil {
		// Data is still available; the accumulator simply cannot hold n more bits
		// alongside the current unaligned remainder (nbits > 64-n, so nbits is
		// 57..63 and n is 58..64). Take the whole remainder as the high part, then
		// read the rest from a freshly refilled accumulator. got + (n-got) == n and
		// each part is <= 64, so no shift-by->=64 and no second overflow.
		hi := r.acc >> (64 - r.nbits)
		got := r.nbits
		r.acc = 0
		r.nbits = 0
		if r.tap != nil {
			if fc := r.consumedBytes(); fc > r.tapCur {
				r.emitTaps(fc)
			}
		}
		lo, err := r.ReadBits(n - got)
		if err != nil {
			// The high part was already consumed, so an EOF while fetching the low
			// part is a truncated value, not a clean end of stream.
			if errors.Is(err, io.EOF) {
				return 0, io.ErrUnexpectedEOF
			}
			return 0, err
		}
		return hi<<(n-got) | lo, nil
	}
	// r.err != nil: genuine EOF / truncation / I/O error.
	if r.nbits == 0 {
		return 0, r.err // io.EOF (clean end at byte boundary) or the real error
	}
	if errors.Is(r.err, io.EOF) {
		return 0, io.ErrUnexpectedEOF // some bits present but fewer than n: truncated
	}
	return 0, r.err // some bits present, real I/O error
}

// ReadSigned reads n bits and sign-extends them as a two's-complement integer.
func (r *Reader) ReadSigned(n uint) (int64, error) {
	if n == 0 {
		return 0, nil
	}
	u, err := r.ReadBits(n)
	if err != nil {
		return 0, err
	}
	shift := 64 - n
	return int64(u<<shift) >> shift, nil
}

// ReadUnary counts zero bits up to and including the terminating one bit and
// returns the count of zeros. It scans zeros across the whole accumulator word via
// bits.LeadingZeros64, so a long zero run costs one iteration per 64-bit word.
func (r *Reader) ReadUnary() (uint64, error) {
	var zeros uint64
	for {
		if r.nbits == 0 {
			r.fill()
			if r.nbits == 0 {
				return 0, r.err // io.EOF or real error (frame layer translates EOF)
			}
		}
		lz := uint(bits.LeadingZeros64(r.acc)) // valid bits at top; low bits are 0
		if lz >= r.nbits {
			// Every valid bit is zero: consume them all and refill.
			zeros += uint64(r.nbits)
			r.acc = 0
			r.nbits = 0
			if r.tap != nil {
				if fc := r.consumedBytes(); fc > r.tapCur {
					r.emitTaps(fc)
				}
			}
			continue
		}
		// Terminating 1 is at position lz from the MSB, within the valid region.
		zeros += uint64(lz)
		consume := lz + 1
		r.acc <<= consume
		r.nbits -= consume
		if r.tap != nil {
			if fc := r.consumedBytes(); fc > r.tapCur {
				r.emitTaps(fc)
			}
		}
		return zeros, nil
	}
}

// ReadRice reads one folded Rice symbol. The returned quotient is checked by
// the caller before it can be shifted out of range.
func (r *Reader) ReadRice(k uint) (uint64, uint64, error) {
	zeros := uint(bits.LeadingZeros64(r.acc))
	used := zeros + 1 + k
	if used <= r.nbits {
		remainder := (r.acc << (zeros + 1)) >> (64 - k)
		r.acc <<= used
		r.nbits -= used
		if r.tap != nil {
			r.emitTaps(r.consumedBytes())
		}
		return uint64(zeros), remainder, nil
	}
	quotient, err := r.ReadUnary()
	if err != nil {
		return 0, 0, err
	}
	remainder, err := r.ReadBits(k)
	return quotient, remainder, err
}

// SkipToByteBoundary discards remaining bits in the current partial byte so the
// next read starts on a byte boundary. The skipped byte is tapped if it had been
// partially consumed.
func (r *Reader) SkipToByteBoundary() error {
	rem := r.nbits & 7
	if rem == 0 {
		return nil // already byte-aligned: no tap
	}
	r.acc <<= rem // discard the low rem bits of the current partial byte
	r.nbits -= rem
	if r.tap != nil {
		if fc := r.consumedBytes(); fc > r.tapCur {
			r.emitTaps(fc) // the straddling byte is now fully consumed -> tapped once
		}
	}
	return nil
}
