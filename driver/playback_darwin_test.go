//go:build darwin && !ios

package driver

import (
	"testing"

	"github.com/BeatGlow/audio"
)

// A layout counts as positioned only when the device has every channel,
// because CoreAudio mixes a missing channel with an unnormalized downmix that
// can clip. Playback then falls back to audio.ConvertLayout. A real CoreAudio
// stream is needed to reach this through Connect, so the rule is tested
// directly.
func TestDeviceHasAllChannels_RefusesLayoutsWithChannelsTheDeviceLacks(t *testing.T) {
	for _, tc := range []struct {
		name           string
		device, layout audio.Layout
		want           bool
	}{
		{"same layout", audio.Surround51Layout, audio.Surround51Layout, true},
		{"device has extra channels", audio.Surround51Layout, audio.StereoLayout, true},
		{"device lacks channels", audio.StereoLayout, audio.Surround51Layout, false},
		{"empty layout", audio.StereoLayout, nil, true},
		{"empty device", nil, audio.MonoLayout, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := deviceHasAllChannels(tc.device, tc.layout); got != tc.want {
				t.Fatalf("deviceHasAllChannels(%v, %v) = %v, want %v", tc.device, tc.layout, got, tc.want)
			}
		})
	}
}
