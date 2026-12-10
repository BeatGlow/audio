package bits_test

import (
	"io"
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio/internal/bits"
)

// referenceRead reads n bits one at a time from the spec: bit 0 is the most
// significant bit of byte 0.
func referenceRead(data []byte, pos, n int) uint64 {
	var v uint64
	for i := range n {
		p := pos + i
		v = v<<1 | uint64(data[p/8]>>(7-p%8)&1)
	}
	return v
}

func testData(n int) []byte {
	rng := rand.New(rand.NewPCG(1, 2))
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(rng.Uint32())
	}
	return data
}

// A decoder that reads fields at the wrong value desynchronizes the whole
// stream, so every width at every alignment, including near the end of the
// data, must match the bit-by-bit definition.
func TestReadMatchesBitOrder(t *testing.T) {
	data := testData(24)
	for width := 0; width <= 64; width++ {
		for pos := 0; pos+width <= 8*len(data); pos++ {
			r := bits.New(data)
			r.Pos = pos
			var got uint64
			if width <= 32 {
				got = uint64(r.Read(width))
			} else {
				got = r.Read64(width)
			}
			if want := referenceRead(data, pos, width); got != want || r.Err != nil || r.Pos != pos+width {
				t.Fatalf("width %d at %d: got %#x pos %d err %v, want %#x", width, pos, got, r.Pos, r.Err, want)
			}
		}
	}
}

// A truncated packet must fail the decode, not return invented bits, and a
// failed read must not move the position or let later reads succeed.
func TestShortReadLatchesError(t *testing.T) {
	for name, read := range map[string]func(*bits.Reader){
		"too wide": func(r *bits.Reader) { r.Read(33) },
		"negative": func(r *bits.Reader) { r.Read(-1) },
		"past end": func(r *bits.Reader) { r.Read(17) },
		"skip":     func(r *bits.Reader) { r.Skip(17) },
		"read64":   func(r *bits.Reader) { r.Read64(17) },
	} {
		t.Run(name, func(t *testing.T) {
			r := bits.New([]byte{0xff, 0xff})
			r.Skip(1)
			read(&r)
			if r.Err != io.ErrUnexpectedEOF || r.Pos != 1 {
				t.Fatalf("err %v pos %d, want ErrUnexpectedEOF at 1", r.Err, r.Pos)
			}
			if r.Read(1) != 0 || r.Pos != 1 {
				t.Fatal("read after error returned data or moved")
			}
		})
	}
}

// The end of a window bounds the reads even when the data continues, which
// is how a decoder confines a sub-element to its declared length.
func TestEndLimitsReads(t *testing.T) {
	r := bits.New([]byte{0xff, 0xff})
	r.End = 12
	if r.Read(12) != 0xfff || r.Err != nil {
		t.Fatal("read inside the window failed")
	}
	r.Read(1)
	if r.Err != io.ErrUnexpectedEOF {
		t.Fatalf("read past End: err %v", r.Err)
	}
}

func TestSignedAlignPeekSub(t *testing.T) {
	r := bits.New([]byte{0b1010_1111, 0b0000_0001, 0xaa})
	if got := r.Signed(4); got != -6 {
		t.Fatalf("Signed(4) = %d, want -6", got)
	}
	if v, ok := r.Peek(4); !ok || v != 0xf || r.Pos != 4 {
		t.Fatalf("Peek = %#x %v at %d", v, ok, r.Pos)
	}
	r.Skip(1)
	r.Align()
	if r.Pos != 8 {
		t.Fatalf("Align stopped at %d, want 8", r.Pos)
	}
	sub, ok := r.Sub(8)
	if !ok || r.Pos != 16 || sub.Read(8) != 1 || sub.Remaining() != 0 {
		t.Fatalf("Sub failed: ok %v pos %d", ok, r.Pos)
	}
	if _, ok := r.Sub(9); ok || r.Err != nil || r.Pos != 16 {
		t.Fatal("oversized Sub changed the reader")
	}
	if _, ok := r.Peek(9); ok || r.Err != nil {
		t.Fatal("oversized Peek set an error")
	}
}
