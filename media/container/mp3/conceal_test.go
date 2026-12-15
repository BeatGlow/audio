package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// mp3Frames splits an MPEG-1 Layer III file without tags into frames.
func mp3Frames(t *testing.T, data []byte) [][]byte {
	t.Helper()
	bitrates := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	rates := [4]int{44100, 48000, 32000}
	var frames [][]byte
	for len(data) >= 4 {
		if data[0] != 0xff || data[1]&0xfe != 0xfa {
			t.Fatalf("no MPEG-1 Layer III frame after %d frames", len(frames))
		}
		n := 144000*bitrates[data[2]>>4]/rates[data[2]>>2&3] + int(data[2]>>1&1)
		frames = append(frames, data[:n])
		data = data[n:]
	}
	return frames
}

// readAll reads every frame and returns the PCM and the final error.
func readAll(t *testing.T, input []byte, o ...media.ReaderOption) (audio.Buffer[float32], error) {
	t.Helper()
	r, err := media.NewReader[float32](t.Context(), bytes.NewReader(input), o...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	out := make(audio.Buffer[float32], len(r.PCMFormat().Layout))
	buf := audio.NewBuffer[float32](len(out), 4096)
	for {
		n, err := r.ReadFrames(buf)
		for ch := range out {
			out[ch] = append(out[ch], buf[ch][:n]...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return out, err
		}
	}
}

// A frame that selects a reserved Huffman table ends the read, unless
// WithConcealCorrupt plays it as one frame of silence.
func TestConcealCorruptFrame(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "mp3-left-44100.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	frames := mp3Frames(t, data)
	clean, err := readAll(t, data)
	if err != nil {
		t.Fatal(err)
	}

	const bad = 10
	damaged := bytes.Clone(data)
	at := 0
	for _, f := range frames[:bad] {
		at += len(f)
	}
	// MPEG-1 stereo side information: main_data_begin (9), private_bits
	// (3) and scfsi (8), then granule 0 channel 0: part2_3_length (12),
	// big_values (9), global_gain (8) and scalefac_compress (4), so
	// window_switching_flag is bit 53 and table_select[0] bits 54 to 58.
	side := at + 4
	if damaged[at+1]&1 == 0 {
		side += 2
	}
	if damaged[side+53/8]>>(7-53%8)&1 != 0 {
		t.Skip("granule 0 of the damaged frame switches windows")
	}
	for i, v := range [5]byte{0, 0, 1, 0, 0} { // table 4 is reserved
		pos := side*8 + 54 + i
		damaged[pos/8] = damaged[pos/8]&^(0x80>>(pos%8)) | v<<7>>(pos%8)
	}

	if _, err := readAll(t, damaged); !errors.Is(err, media.ErrCorrupt) {
		t.Fatalf("without concealment: %v, want media.ErrCorrupt", err)
	}
	got, err := readAll(t, damaged, media.WithConcealCorrupt())
	if err != nil {
		t.Fatalf("with concealment: %v", err)
	}
	var notified []error
	counted, err := readAll(t, damaged, media.WithConcealNotify(func(err error) {
		notified = append(notified, err)
	}))
	if err != nil {
		t.Fatalf("with WithConcealNotify: %v", err)
	}
	if len(notified) != 1 || !errors.Is(notified[0], media.ErrCorrupt) {
		t.Fatalf("WithConcealNotify reported %v, want one media.ErrCorrupt", notified)
	}
	if counted.Frames() != got.Frames() {
		t.Fatalf("WithConcealNotify read %d frames, WithConcealCorrupt %d", counted.Frames(), got.Frames())
	}
	for c := range got {
		for i := range got[c] {
			if counted[c][i] != got[c][i] {
				t.Fatalf("WithConcealNotify sample %d.%d differs from WithConcealCorrupt", c, i)
			}
		}
	}
	if got.Frames() != clean.Frames() {
		t.Fatalf("%d frames, want %d as without damage", got.Frames(), clean.Frames())
	}
	// The damaged frame plays as one frame of silence, and the output
	// equals the clean decode again within three frames, once the filter
	// history is rebuilt. The reservoir holds the damaged frame's main
	// data, so the frames after it decode their own.
	first := -1
	for i := range got[0] {
		if got[0][i] != clean[0][i] {
			first = i
			break
		}
	}
	if first < 0 {
		t.Fatal("the damaged frame decoded like the clean one")
	}
	for i, v := range got[0][first : first+1152] {
		if v != 0 {
			t.Fatalf("sample %d of the concealed frame is %g, want silence", i, v)
		}
	}
	for i := first + 3*1152; i < got.Frames(); i++ {
		if got[0][i] != clean[0][i] || got[1][i] != clean[1][i] {
			t.Fatalf("sample %d differs from the clean decode, %d after the damaged frame", i, i-first)
		}
	}
}
