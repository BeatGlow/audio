package m4a

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// boxBytes builds an ISO/IEC 14496-12 box (clause 4.2, Object structure): a
// 32-bit big-endian size that counts the whole box including the header,
// then the 32-bit type, then the payload. size is written as given so tests
// can state a size that disagrees with the payload.
func boxBytes(size uint32, typ string, payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b, size)
	copy(b[4:], typ)
	return append(b, payload...)
}

// ftypBox is a well-formed 20-byte File Type box (clause 4.3): major brand,
// minor version and one compatible brand.
func ftypBox() []byte {
	return boxBytes(20, "ftyp", []byte("M4A \x00\x00\x00\x00M4A "))
}

func TestZeroBytesBeforeMoovAreNoAudio(t *testing.T) {
	// A box type is a printable four-character code, so an all-zero header
	// is space reserved for data that has not been written yet.
	for _, zeros := range []int{8, 16, 64} {
		file := append(ftypBox(), make([]byte, zeros)...)
		_, err := NewReader(bytes.NewReader(file))
		if !errors.Is(err, media.ErrNoAudio) {
			t.Errorf("%d zero bytes after ftyp: err = %v; want ErrNoAudio", zeros, err)
		}
	}
}

func TestBoxPastInputIsCorruptAndUnexpectedEOF(t *testing.T) {
	// The box claims 1000 bytes and the input ends after 8: a file that is
	// still being copied.
	file := append(ftypBox(), boxBytes(1000, "free", nil)...)
	_, err := NewReader(bytes.NewReader(file))
	if !errors.Is(err, ErrCorrupt) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("box past end: err = %v; want ErrCorrupt and io.ErrUnexpectedEOF", err)
	}
}

func TestBoxSmallerThanHeaderIsCorruptOnly(t *testing.T) {
	// Clause 4.2: size covers the 8-byte header, so a size of 4 can never be
	// valid. That is malformed, not truncated.
	file := append(ftypBox(), boxBytes(4, "free", nil)...)
	_, err := NewReader(bytes.NewReader(file))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("box size 4: err = %v; want ErrCorrupt", err)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, media.ErrNoAudio) {
		t.Errorf("box size 4: err = %v; must not match io.ErrUnexpectedEOF or ErrNoAudio", err)
	}
}

func TestTrailingZerosAfterMoovStillOpen(t *testing.T) {
	data, err := os.ReadFile("../../testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	// Zero padding after the last box is tolerated once moov was seen (a
	// preallocated file); the same bytes before moov mean no audio yet.
	for _, pad := range []int{4, 8, 64} {
		file := append(bytes.Clone(data), make([]byte, pad)...)
		if _, err := NewReader(bytes.NewReader(file)); err != nil {
			t.Errorf("%d trailing zero bytes: %v", pad, err)
		}
	}
}
