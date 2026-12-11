//go:build !ios

package coreaudio

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
)

func channelLayoutBytes(tag uint32, labels ...uint32) []byte {
	data := make([]byte, layoutHeader+len(labels)*descriptionSize)
	binary.NativeEndian.PutUint32(data, tag)
	binary.NativeEndian.PutUint32(data[8:], uint32(len(labels)))
	for i, label := range labels {
		binary.NativeEndian.PutUint32(data[layoutHeader+i*descriptionSize:], label)
	}
	return data
}

func TestDecodeLayout_RoundTripsLabeledAndUnlabeledDeviceLayouts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels []uint32
		want   audio.Layout
	}{
		{"stereo", []uint32{labelLeft, labelRight}, audio.StereoLayout},
		{"unlabeled stereo", []uint32{labelUnknown, labelUnknown}, audio.StereoLayout},
		{"unlabeled mono", []uint32{labelUnused}, audio.MonoLayout},
		{"5.1", []uint32{labelLeft, labelRight, labelCenter, labelLFE, labelLeftSurround, labelRightSurround}, audio.Surround51Layout},
		{"7.1", []uint32{labelLeft, labelRight, labelCenter, labelLFE, labelLeftSurround, labelRightSurround, labelRearLeft, labelRearRight},
			audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight}},
		{"5.1 side", []uint32{labelLeft, labelRight, labelCenter, labelLFE, labelLeftSurroundDirect, labelRightSurroundDirect},
			audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.SideLeft, audio.SideRight}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeLayout(channelLayoutBytes(useDescriptions, tc.labels...))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			data, err := encodeLayout(got)
			if err != nil {
				t.Fatal(err)
			}
			if back, err := decodeLayout(data); err != nil || !slices.Equal(back, got) {
				t.Fatalf("round trip %v, %v", back, err)
			}
		})
	}
}

// A malformed or ambiguous CoreAudio layout must not become a channel order
// the driver would then trust.
func TestDecodeLayout_RejectsMalformedOrAmbiguousLayouts(t *testing.T) {
	if _, err := encodeLayout(audio.Layout{audio.FrontLeft, audio.FrontRight, audio.BottomFrontCenter}); err == nil {
		t.Error("encoded a channel without a label")
	}
	for name, data := range map[string][]byte{
		"short":         make([]byte, 8),
		"tag":           channelLayoutBytes(1<<16|6, labelLeft),
		"truncated":     channelLayoutBytes(useDescriptions, labelLeft, labelRight)[:layoutHeader+descriptionSize],
		"unknown label": channelLayoutBytes(useDescriptions, labelLeft, labelUnknown),
		"empty":         channelLayoutBytes(useDescriptions),
		"unlabeled 5.1": channelLayoutBytes(useDescriptions, labelUnknown, labelUnknown, labelUnknown, labelUnknown, labelUnknown, labelUnknown),
		"repeated":      channelLayoutBytes(useDescriptions, labelLeft, labelLeft),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeLayout(data); err == nil {
				t.Error("decoded")
			}
		})
	}
}

// Devices can report a standard layout tag or a channel bitmap instead of
// channel descriptions. The tag and bitmap values come from Apple's
// AudioChannelLayoutTag and AudioChannelBitmap documentation:
// https://developer.apple.com/documentation/coreaudiotypes/audiochannellayouttag
// https://developer.apple.com/documentation/coreaudiotypes/audiochannelbitmap
func TestExpandLayout_TagsAndBitmapsBecomeChannels(t *testing.T) {
	api, err := loadNative()
	if err != nil {
		t.Skipf("CoreAudio unavailable: %v", err)
	}
	bitmapLayout := func(bits uint32) []byte {
		data := channelLayoutBytes(useBitmap)
		binary.NativeEndian.PutUint32(data[4:], bits)
		return data
	}
	for _, tc := range []struct {
		name string
		data []byte
		want audio.Layout
	}{
		// kAudioChannelLayoutTag_Mono is (100<<16)|1.
		{"mono tag", channelLayoutBytes(100<<16 | 1), audio.MonoLayout},
		// kAudioChannelLayoutTag_Stereo is (101<<16)|2, the tag the
		// failing device reported as 0x650002.
		{"stereo tag", channelLayoutBytes(101<<16 | 2), audio.StereoLayout},
		// kAudioChannelLayoutTag_MPEG_5_1_A is (121<<16)|6: L R C LFE Ls Rs.
		{"5.1 tag", channelLayoutBytes(121<<16 | 6), audio.Surround51Layout},
		// kAudioChannelBit_Left, Right, Center and LFE are bits 0 to 3.
		{"bitmap", bitmapLayout(1<<0 | 1<<1 | 1<<2 | 1<<3),
			audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer}},
		{"descriptions", channelLayoutBytes(useDescriptions, labelLeft, labelRight), audio.StereoLayout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expanded, err := api.expandLayout(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeLayout(expanded)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPlaybackLayout_DefaultOutputHasChannels(t *testing.T) {
	api, err := loadNative()
	if err != nil {
		t.Skipf("CoreAudio unavailable: %v", err)
	}
	if api.defaultPlaybackID() == 0 {
		t.Skip("no default output")
	}
	layout, err := PlaybackLayout(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("default output layout %v", layout)
	if len(layout) == 0 {
		t.Fatal("empty layout")
	}
}
