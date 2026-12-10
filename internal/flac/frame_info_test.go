package flac

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
)

// fixtureFirstFrame returns the STREAMINFO and the frames of the mono
// fixture, which has four frames of 4096 samples and counts samples in its
// frame headers.
func fixtureFirstFrame(t *testing.T) (StreamHeader, []byte) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	info, err := ParseStreamHeader(data[:42])
	if err != nil {
		t.Fatal(err)
	}
	return info, data[42:]
}

func TestHeaderParser(t *testing.T) {
	info, frames := fixtureFirstFrame(t)
	p := NewHeaderParser()
	got, err := p.Parse(frames, info.StreamInfo)
	if err != nil {
		t.Fatal(err)
	}
	want := FrameInfo{BlockSize: 4096, SampleRate: 16000, BitDepth: 16, Channels: 1, Variable: true, Number: 0}
	if got != want {
		t.Fatalf("header = %+v, want %+v", got, want)
	}

	// Every cut inside the header reports a cut-off header, and a damaged
	// header fails its checksum.
	for n := 1; n < 6; n++ {
		if _, err := p.Parse(frames[:n], info.StreamInfo); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("header cut at %d: %v", n, err)
		}
	}
	for i := range 6 {
		damaged := bytes.Clone(frames[:16])
		damaged[i] ^= 0x04
		if _, err := p.Parse(damaged, info.StreamInfo); err == nil {
			t.Errorf("header damaged at byte %d was accepted", i)
		}
	}
	if _, err := p.Parse(nil, info.StreamInfo); err == nil {
		t.Error("empty input was accepted")
	}
	// The parser can be reused after a failure.
	if got, err := p.Parse(frames, info.StreamInfo); err != nil || got != want {
		t.Fatalf("header after failures = %+v, %v", got, err)
	}
}

func TestResetBytesDecodesWithoutCopying(t *testing.T) {
	info, frames := fixtureFirstFrame(t)
	r := NewReaderSize(nil, 16)
	var f Frame
	for range 3 { // The same reader serves frame after frame.
		r.ResetBytes(frames)
		if err := Decode(r, info.StreamInfo, &f); err != nil {
			t.Fatal(err)
		}
		if f.BlockSize != 4096 || len(f.Channels) != 1 {
			t.Fatalf("frame = %d samples, %d channels", f.BlockSize, len(f.Channels))
		}
	}

	// Decoding stops at the frame, and the rest stays unread.
	r.ResetBytes(frames)
	if err := Decode(r, info.StreamInfo, &f); err != nil {
		t.Fatal(err)
	}
	size := len(frames) - r.BufferedInput()
	if size <= 0 || size >= len(frames) {
		t.Fatalf("the first frame is %d of %d bytes", size, len(frames))
	}
	r.ResetBytes(frames[:size])
	if err := Decode(r, info.StreamInfo, &f); err != nil || r.BufferedInput() != 0 {
		t.Fatalf("frame alone: %v, %d bytes unread", err, r.BufferedInput())
	}

	// A frame cut short is an unexpected end, not a checksum failure.
	r.ResetBytes(frames[:size-1])
	if err := Decode(r, info.StreamInfo, &f); !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		t.Errorf("cut frame: %v", err)
	}
}
