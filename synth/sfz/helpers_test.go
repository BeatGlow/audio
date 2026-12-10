package sfz

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"testing/fstest"

	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/synth"
)

// wavBytes writes 16-bit PCM WAV with the interleaved samples.
func wavBytes(rate, channels int, pcm []int16) []byte {
	var b bytes.Buffer
	data := len(pcm) * 2
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+data))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{
		uint32(16), uint16(1), uint16(channels), uint32(rate), uint32(rate * channels * 2),
		uint16(channels * 2), uint16(16),
	} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(data))
	_ = binary.Write(&b, binary.LittleEndian, pcm)
	return b.Bytes()
}

// sineWav is one second of a sine at hz, mono.
func sineWav(rate int, hz float64) []byte {
	pcm := make([]int16, rate)
	for i := range pcm {
		pcm[i] = int16(16000 * math.Sin(2*math.Pi*hz*float64(i)/float64(rate)))
	}
	return wavBytes(rate, 1, pcm)
}

// rampWav has n frames of value i, so frame positions are visible.
func rampWav(n int) []byte {
	pcm := make([]int16, n)
	for i := range pcm {
		pcm[i] = int16(i)
	}
	return wavBytes(8000, 1, pcm)
}

// files makes a file system with the SFZ text at main.sfz, and a ramp sample
// of 100 frames at a.wav and b.wav.
func files(sfz string) fstest.MapFS {
	return fstest.MapFS{
		"main.sfz": {Data: []byte(sfz)},
		"a.wav":    {Data: rampWav(100)},
		"b.wav":    {Data: rampWav(50)},
	}
}

func load(t *testing.T, fsys fstest.MapFS, opts LoadOptions) (*synth.Wavetable, Info) {
	t.Helper()
	wt, info, err := LoadWithOptions(fsys, "main.sfz", opts)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return wt, info
}

// regions loads the SFZ text and returns the regions of its preset.
func regions(t *testing.T, sfz string) ([]synth.Region, Info) {
	t.Helper()
	wt, info := load(t, files(sfz), LoadOptions{})
	return wt.Presets[0].Regions, info
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}
