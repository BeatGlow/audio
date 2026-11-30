package dsd_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/dsd"
)

func TestOpenWavPackDSDPreservesCompressedStereoBits(t *testing.T) {
	input, err := os.Open("../testdata/stereo-dsd.wv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })

	source, err := dsd.OpenWavPackDSD(t.Context(), input)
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
