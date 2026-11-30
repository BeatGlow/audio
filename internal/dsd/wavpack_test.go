package dsd

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestOpenWavPackDSDPreservesCompressedStereoBits(t *testing.T) {
	input, err := os.Open("../../codec/testdata/stereo-dsd.wv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })

	source, err := OpenWavPackDSD(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	format := source.DSDFormat()
	if format.RateHz != 2822400 || format.SampleCount != 32768 || len(format.Layout) != 2 {
		t.Fatalf("DSD format = %+v, want DSD64 stereo with 32768 samples", format)
	}
	packed, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != 4096*2 {
		t.Fatalf("decoded %d bytes, want %d", len(packed), 4096*2)
	}
	channels := [2][]byte{make([]byte, len(packed)/2), make([]byte, len(packed)/2)}
	for i := range channels[0] {
		channels[0][i], channels[1][i] = packed[2*i], packed[2*i+1]
	}
	want := [2]string{
		"427a252babb09322a5eec816ed9c302e217fe4f603b9e03ab4f610f84d59fb44",
		"4c2772315994cda6d158e93fe0ca980003b8281a31146e70b81d555460dd6c33",
	}
	for channel := range channels {
		if got := fmt.Sprintf("%x", sha256.Sum256(channels[channel])); got != want[channel] {
			t.Fatalf("channel %d hash = %s, want %s", channel+1, got, want[channel])
		}
	}
}

func TestOpenWavPackDSDPreservesDenseStereoBits(t *testing.T) {
	// WavPack 5.9.0 -f encoded this synthetic DSD64 stereo block with
	// more than 64 nonzero symbols in each history bin.
	input, err := os.Open("../../codec/testdata/wavpack-dsd-dense-stereo.wv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })

	source, err := OpenWavPackDSD(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })

	packed, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != 2048*2 {
		t.Fatalf("decoded %d bytes, want %d", len(packed), 2048*2)
	}
	const want = "ea47af19509ce4ed9d8569f374e2e277a3722f5b4080f33b0ccfa9ce2ea627da"
	if got := fmt.Sprintf("%x", sha256.Sum256(packed)); got != want {
		t.Fatalf("decoded stereo hash = %s, want %s", got, want)
	}
}

func TestOpenWavPackDSDDecodesMultichannelBlockGroups(t *testing.T) {
	input, err := os.Open("../../codec/testdata/wavpack-dsd-6ch.wv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })

	source, err := OpenWavPackDSD(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	format := source.DSDFormat()
	if format.RateHz != 2822400 || format.SampleCount != 8192*8 || !slices.Equal(format.Layout, audio.Surround51Layout) {
		t.Fatalf("DSD format = %+v, want DSD64 with 8192 samples and 5.1 channels", format)
	}
	packed, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != 8192*6 {
		t.Fatalf("decoded %d bytes, want %d", len(packed), 8192*6)
	}
	for sample := 0; sample < 8192; sample++ {
		for channel := 0; channel < 6; channel++ {
			want := byte(0x11*(channel+1) + sample*(channel*2+1))
			if got := packed[sample*6+channel]; got != want {
				t.Fatalf("sample %d channel %d = %#02x, want %#02x", sample, channel, got, want)
			}
		}
	}
}
