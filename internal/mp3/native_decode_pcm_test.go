package mp3_test

import (
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/mp3"
)

func TestMPEG1PCMDecoderKeepsMixedWindowTransitionsAligned(t *testing.T) {
	// Three synthetic 128 kb/s mono frames at 48 kHz. Each granule codes
	// the same 25 pairs with Table B.7 book 1. The first two frames switch
	// from normal to mixed start, short, then stop windows.
	const header = "fffb94c0"
	const data = "0a3f840ff03f220a3f840ff03f22"
	side := [...]string{
		"000000e0337c008420001c066f82c21000",
		"000000e0337c1a1080001c066f83c21000",
		"000000e0337c008420001c066f80108400",
	}
	var d mp3.LayerIIIPCMDecoder
	var samples [3 * 1152]float32
	for i, fields := range side {
		frame := make([]byte, 384)
		copy(frame, nativeFrameBytes(t, header+fields+data))
		if i == 1 {
			if _, err := d.DecodeFrameSized(frame, nil, 0); !errors.Is(err, io.ErrShortBuffer) {
				t.Fatalf("short output error = %v, want io.ErrShortBuffer", err)
			}
		}
		info, err := d.DecodeFrameSized(frame, samples[i*1152:(i+1)*1152], 0)
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if info.SampleRate != 48_000 || info.Channels != 1 || info.Bytes != len(frame) {
			t.Fatalf("frame %d reports rate %d, channels %d, bytes %d",
				i, info.SampleRate, info.Channels, info.Bytes)
		}
	}

	// PCM probes from FFmpeg's mp3float decoder on the same frames.
	want := [...]struct {
		index int
		value float64
	}{
		{127, 0.0001653082},
		{500, 0.0580271222},
		{900, 0.1470389813},
		{1144, -0.0902553871},
		{1200, 0.0329726599},
		{1300, -0.0095089730},
		{1450, 0.0287665427},
		{1700, -0.1145386696},
		{1850, -0.0456695519},
		{2140, -0.0247739628},
		{2300, -0.0361089222},
		{2750, -0.0074205883},
		{3400, -0.0200124476},
	}
	for _, sample := range want {
		got := float64(samples[sample.index])
		if math.IsNaN(got) || math.Abs(got-sample.value) > 2e-7 {
			t.Errorf("PCM[%d] = %.10f, want %.10f", sample.index, got, sample.value)
		}
	}

	d.Reset()
	frame := make([]byte, 384)
	copy(frame, nativeFrameBytes(t, header+side[0]+data))
	var again [1152]float32
	if _, err := d.DecodeFrameSized(frame, again[:], 0); err != nil {
		t.Fatal(err)
	}
	if again != [1152]float32(samples[:1152]) {
		t.Fatal("reset retained synthesis history")
	}
}
