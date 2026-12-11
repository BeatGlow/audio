package aiff_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aiff"
)

// buildAIFF assembles a FORM/AIFF file with a COMM chunk and an SSND chunk
// holding two 16-bit mono frames, following the layout of the Audio
// Interchange File Format 1.3 specification (Apple, 1989): the FORM chunk
// (ckID "FORM", big-endian ckSize, formType "AIFF"), the Common Chunk (18
// bytes: numChannels u16, numSampleFrames u32, sampleSize u16, sampleRate as
// an 80-bit IEEE 754 extended number) and the Sound Data Chunk (offset u32,
// blockSize u32, then the sample points).
func buildAIFF(channels uint16, rate [10]byte) []byte {
	comm := make([]byte, 18)
	binary.BigEndian.PutUint16(comm[0:], channels)
	binary.BigEndian.PutUint32(comm[2:], 2) // numSampleFrames
	binary.BigEndian.PutUint16(comm[6:], 16)
	copy(comm[8:], rate[:])

	ssnd := make([]byte, 8+4) // offset, blockSize, two 16-bit samples
	binary.BigEndian.PutUint16(ssnd[8:], 0x1234)
	binary.BigEndian.PutUint16(ssnd[10:], 0xedcc)

	var body bytes.Buffer
	body.WriteString("AIFF")
	for _, c := range []struct {
		id   string
		data []byte
	}{{"COMM", comm}, {"SSND", ssnd}} {
		body.WriteString(c.id)
		_ = binary.Write(&body, binary.BigEndian, uint32(len(c.data)))
		body.Write(c.data)
	}
	var file bytes.Buffer
	file.WriteString("FORM")
	_ = binary.Write(&file, binary.BigEndian, uint32(body.Len()))
	file.Write(body.Bytes())
	return file.Bytes()
}

// rate44100 is 44100 Hz as an 80-bit extended number: sign 0, exponent
// 0x400E (bias 16383, 2^15), explicit-integer mantissa 0xAC44 << 48.
var rate44100 = [10]byte{0x40, 0x0e, 0xac, 0x44}

func openAIFF(t *testing.T, file []byte) error {
	t.Helper()
	r := bytes.NewReader(file)
	d, err := aiff.Container{}.NewDemuxer(t.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, media.DemuxOptions{})
	if err == nil {
		_ = d.Close()
	}
	return err
}

func TestNoAudioZeroCommonChunk(t *testing.T) {
	// A COMM chunk that is entirely zero is space reserved by a writer that
	// has not filled it in yet.
	err := openAIFF(t, buildAIFF(0, [10]byte{}))
	if !errors.Is(err, media.ErrNoAudio) {
		t.Fatalf("zero COMM: err = %v; want ErrNoAudio", err)
	}
	if errors.Is(err, media.ErrUnsupported) {
		t.Errorf("zero COMM: err = %v; must not be ErrUnsupported", err)
	}
}

func TestInvalidCommonChunkIsUnsupported(t *testing.T) {
	// numChannels 0 with a valid sampleRate is a filled-in but invalid
	// Common Chunk (the specification requires numChannels >= 1), so it is
	// not "no audio yet".
	err := openAIFF(t, buildAIFF(0, rate44100))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("0 channels at 44100 Hz: err = %v; want ErrUnsupported", err)
	}
	if errors.Is(err, media.ErrNoAudio) {
		t.Errorf("0 channels at 44100 Hz: err = %v; must not be ErrNoAudio", err)
	}

	// One channel with a zero sample rate is likewise invalid, not empty.
	err = openAIFF(t, buildAIFF(1, [10]byte{}))
	if !errors.Is(err, media.ErrUnsupported) || errors.Is(err, media.ErrNoAudio) {
		t.Errorf("1 channel at 0 Hz: err = %v; want ErrUnsupported only", err)
	}
}

func TestValidCommonChunkOpens(t *testing.T) {
	if err := openAIFF(t, buildAIFF(1, rate44100)); err != nil {
		t.Fatalf("valid file: %v", err)
	}
}
