package audio_test

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestLayoutFromMaskUsesShortSpeakerCodesInPlaneOrder(t *testing.T) {
	const channels = 18
	const mask = (1 << channels) - 1
	want := audio.Layout{
		"FL",
		"FR",
		"FC",
		"LFE",
		"BL",
		"BR",
		"FLC",
		"FRC",
		"BC",
		"SL",
		"SR",
		"TC",
		"TFL",
		"TFC",
		"TFR",
		"TBL",
		"TBC",
		"TBR",
	}
	got := audio.LayoutFromMask(channels, mask)
	if !slices.Equal(got, want) {
		t.Fatalf("LayoutFromMask(%d, %#x) = %v, want %v", channels, mask, got, want)
	}
}
