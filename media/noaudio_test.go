package media_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// noAudioFiles are containers whose header is present but whose audio
// description is still unwritten.
func noAudioFiles() map[string][]byte {
	// RIFF WAVE (Microsoft/IBM Multimedia Programming Interface, 1991,
	// "RIFF" chunk form): a 16-byte PCM fmt chunk, then zero bytes where the
	// data chunk header would be.
	fmtChunk := make([]byte, 8+16)
	copy(fmtChunk, "fmt ")
	binary.LittleEndian.PutUint32(fmtChunk[4:], 16)
	binary.LittleEndian.PutUint16(fmtChunk[8:], 1) // WAVE_FORMAT_PCM
	binary.LittleEndian.PutUint16(fmtChunk[10:], 1)
	binary.LittleEndian.PutUint32(fmtChunk[12:], 8000)
	binary.LittleEndian.PutUint32(fmtChunk[16:], 16000)
	binary.LittleEndian.PutUint16(fmtChunk[20:], 2)
	binary.LittleEndian.PutUint16(fmtChunk[22:], 16)
	wave := []byte("RIFF\x00\x00\x00\x00WAVE")
	wave = append(wave, fmtChunk...)
	wave = append(wave, make([]byte, 32)...)
	binary.LittleEndian.PutUint32(wave[4:], uint32(len(wave)-8))

	// AIFF 1.3 (Apple, 1989), section "Common Chunk": 18 zero bytes.
	aiff := []byte("FORM\x00\x00\x00\x1eAIFFCOMM\x00\x00\x00\x12")
	aiff = append(aiff, make([]byte, 18)...)

	// ISO/IEC 14496-12 clause 4.2: ftyp, then a zero box header.
	mp4 := []byte("\x00\x00\x00\x14ftypM4A \x00\x00\x00\x00M4A ")
	mp4 = append(mp4, make([]byte, 32)...)

	return map[string][]byte{"wave": wave, "aiff": aiff, "mp4": mp4}
}

// onlyReader hides Seek and ReadAt, forcing the forward-only path.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func TestNoAudioEndToEnd(t *testing.T) {
	for name, file := range noAudioFiles() {
		t.Run(name, func(t *testing.T) {
			if _, err := media.Probe(t.Context(), bytes.NewReader(file)); !errors.Is(err, media.ErrNoAudio) {
				t.Errorf("Probe: err = %v; want ErrNoAudio", err)
			}
			if _, err := media.NewReader[float32](t.Context(), bytes.NewReader(file)); !errors.Is(err, media.ErrNoAudio) {
				t.Errorf("NewReader: err = %v; want ErrNoAudio", err)
			}
		})
	}
}

// TestNoAudioForwardOnly checks the forward-only path. WAVE reads the RIFF
// chunks in order and so reports ErrNoAudio on a plain io.Reader. AIFF and MP4
// need random access to locate their chunks and boxes, so on such input they
// report ErrSeekRequired before they can look at the bytes; that is their
// existing behavior, not a loss of ErrNoAudio.
func TestNoAudioForwardOnly(t *testing.T) {
	want := map[string]error{"wave": media.ErrNoAudio, "aiff": media.ErrSeekRequired, "mp4": media.ErrSeekRequired}
	for name, file := range noAudioFiles() {
		t.Run(name, func(t *testing.T) {
			if _, err := media.Probe(t.Context(), onlyReader{bytes.NewReader(file)}); !errors.Is(err, want[name]) {
				t.Errorf("Probe: err = %v; want %v", err, want[name])
			}
			if _, err := media.NewReader[float32](t.Context(), onlyReader{bytes.NewReader(file)}); !errors.Is(err, want[name]) {
				t.Errorf("NewReader: err = %v; want %v", err, want[name])
			}
		})
	}
}

func TestNoAudioWaveCutInsideFmt(t *testing.T) {
	file := noAudioFiles()["wave"][:12+8+6] // ends inside the fmt chunk body
	_, err := media.NewReader[float32](t.Context(), bytes.NewReader(file))
	// The input ends inside a chunk that the RIFF header says is complete.
	// That is truncation, not a file with no data chunk yet, so the demuxer
	// reports io.ErrUnexpectedEOF and not ErrNoAudio.
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v; want io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, media.ErrNoAudio) {
		t.Errorf("err = %v; must not be ErrNoAudio", err)
	}
}
