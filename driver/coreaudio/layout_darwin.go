//go:build !ios

package coreaudio

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"unsafe"

	"github.com/BeatGlow/audio"
)

const (
	preferredLayout = 0x73726e64 // 'srnd', kAudioDevicePropertyPreferredChannelLayout
	queueLayout     = 0x6171636c // 'aqcl', kAudioQueueProperty_ChannelLayout

	// useDescriptions is kAudioChannelLayoutTag_UseChannelDescriptions and
	// useBitmap is kAudioChannelLayoutTag_UseChannelBitmap. Every other tag
	// names a standard layout.
	useDescriptions = 0
	useBitmap       = 1 << 16

	// layoutForTag and layoutForBitmap are kAudioFormatProperty_ChannelLayoutForTag
	// and kAudioFormatProperty_ChannelLayoutForBitmap, which expand a tag or
	// bitmap to channel descriptions.
	layoutForTag    = 0x636d706c // 'cmpl'
	layoutForBitmap = 0x636d7062 // 'cmpb'
	// layoutHeader and descriptionSize are the sizes of the AudioChannelLayout
	// fields before mChannelDescriptions and of one AudioChannelDescription.
	layoutHeader    = 12
	descriptionSize = 20
)

// Labels of AudioChannelDescription.mChannelLabel.
const (
	labelLeft                = 1
	labelRight               = 2
	labelCenter              = 3
	labelLFE                 = 4
	labelLeftSurround        = 5
	labelRightSurround       = 6
	labelLeftCenter          = 7
	labelRightCenter         = 8
	labelCenterSurround      = 9
	labelLeftSurroundDirect  = 10
	labelRightSurroundDirect = 11
	labelTopCenter           = 12
	labelTopFrontLeft        = 13
	labelTopFrontCenter      = 14
	labelTopFrontRight       = 15
	labelTopBackLeft         = 16
	labelTopBackCenter       = 17
	labelTopBackRight        = 18
	labelRearLeft            = 33
	labelRearRight           = 34
	labelLeftWide            = 35
	labelRightWide           = 36
	labelLFE2                = 37
	labelMono                = 42
	labelUnused              = 0
	labelUnknown             = 0xffffffff
)

var labelChannels = map[uint32]audio.Channel{
	labelLeft:                audio.FrontLeft,
	labelRight:               audio.FrontRight,
	labelCenter:              audio.FrontCenter,
	labelLFE:                 audio.Subwoofer,
	labelLeftSurround:        audio.BackLeft,
	labelRightSurround:       audio.BackRight,
	labelLeftCenter:          audio.FrontLeftOfCenter,
	labelRightCenter:         audio.FrontRightOfCenter,
	labelCenterSurround:      audio.BackCenter,
	labelLeftSurroundDirect:  audio.SideLeft,
	labelRightSurroundDirect: audio.SideRight,
	labelTopCenter:           audio.TopCenter,
	labelTopFrontLeft:        audio.TopFrontLeft,
	labelTopFrontCenter:      audio.TopFrontCenter,
	labelTopFrontRight:       audio.TopFrontRight,
	labelTopBackLeft:         audio.TopBackLeft,
	labelTopBackCenter:       audio.TopBackCenter,
	labelTopBackRight:        audio.TopBackRight,
	labelRearLeft:            audio.BackLeft,
	labelRearRight:           audio.BackRight,
	labelLeftWide:            audio.WideFrontLeft,
	labelRightWide:           audio.WideFrontRight,
	labelLFE2:                audio.SecondSubwoofer,
	labelMono:                audio.Mono,
}

// decodeLayout converts an AudioChannelLayout with channel descriptions to a
// layout. One or two unlabeled channels are mono or stereo. CoreAudio 7.1 layouts label the side pair as the surround pair and
// the back pair as the rear surround pair.
func decodeLayout(data []byte) (audio.Layout, error) {
	if len(data) < layoutHeader {
		return nil, fmt.Errorf("CoreAudio channel layout has %d bytes", len(data))
	}
	tag := binary.NativeEndian.Uint32(data)
	count := binary.NativeEndian.Uint32(data[8:])
	if tag != useDescriptions {
		return nil, fmt.Errorf("CoreAudio channel layout tag %#x has no channel descriptions", tag)
	}
	if count == 0 || uint64(count)*descriptionSize > uint64(len(data)-layoutHeader) {
		return nil, fmt.Errorf("CoreAudio channel layout of %d bytes has %d descriptions", len(data), count)
	}
	labels := make([]uint32, count)
	for i := range labels {
		labels[i] = binary.NativeEndian.Uint32(data[layoutHeader+i*descriptionSize:])
	}
	if len(labels) <= 2 && !slices.ContainsFunc(labels, func(label uint32) bool {
		return label != labelUnused && label != labelUnknown
	}) {
		// Built-in speakers leave their channels unlabeled.
		return [...]audio.Layout{nil, audio.MonoLayout, audio.StereoLayout}[len(labels)], nil
	}
	rear := slices.Contains(labels, labelRearLeft) || slices.Contains(labels, labelRearRight)
	layout := make(audio.Layout, len(labels))
	for i, label := range labels {
		ch, ok := labelChannels[label]
		switch {
		case !ok:
			return nil, fmt.Errorf("CoreAudio channel label %d has no position", label)
		case rear && label == labelLeftSurround:
			ch = audio.SideLeft
		case rear && label == labelRightSurround:
			ch = audio.SideRight
		}
		if slices.Contains(layout[:i], ch) {
			return nil, fmt.Errorf("CoreAudio channel label %d repeats channel %s", label, ch)
		}
		layout[i] = ch
	}
	return layout, nil
}

// encodeLayout returns the AudioChannelLayout with channel descriptions for a
// layout, labeled as decodeLayout reads them.
func encodeLayout(layout audio.Layout) ([]byte, error) {
	both := slices.Contains(layout, audio.SideLeft) && slices.Contains(layout, audio.BackLeft)
	data := make([]byte, layoutHeader+len(layout)*descriptionSize)
	binary.NativeEndian.PutUint32(data[8:], uint32(len(layout)))
	for i, ch := range layout {
		var label uint32
		switch {
		case both && ch == audio.SideLeft:
			label = labelLeftSurround
		case both && ch == audio.SideRight:
			label = labelRightSurround
		case both && ch == audio.BackLeft:
			label = labelRearLeft
		case both && ch == audio.BackRight:
			label = labelRearRight
		default:
			for l, c := range labelChannels {
				if c == ch && l != labelRearLeft && l != labelRearRight {
					label = l
					break
				}
			}
		}
		if label == 0 {
			return nil, fmt.Errorf("%w: CoreAudio has no label for channel %s", audio.ErrFormat, ch)
		}
		binary.NativeEndian.PutUint32(data[layoutHeader+i*descriptionSize:], label)
	}
	return data, nil
}

// expandLayout returns an AudioChannelLayout with channel descriptions. A
// device can report its layout as a standard tag, such as
// kAudioChannelLayoutTag_Stereo, or as a channel bitmap; AudioToolbox
// expands both to the descriptions decodeLayout reads.
func (api *nativeAPI) expandLayout(data []byte) ([]byte, error) {
	if len(data) < layoutHeader {
		return nil, fmt.Errorf("CoreAudio channel layout has %d bytes", len(data))
	}
	tag := binary.NativeEndian.Uint32(data)
	if tag == useDescriptions {
		return data, nil
	}
	property, specifier := uint32(layoutForTag), tag
	if tag == useBitmap {
		property, specifier = layoutForBitmap, binary.NativeEndian.Uint32(data[4:])
	}
	var size uint32
	if err := statusError("AudioFormatGetPropertyInfo(ChannelLayout)",
		api.formatPropertySize(property, 4, unsafe.Pointer(&specifier), &size)); err != nil {
		return nil, fmt.Errorf("CoreAudio channel layout tag %#x: %w", tag, err)
	}
	if size < layoutHeader {
		return nil, fmt.Errorf("CoreAudio channel layout tag %#x expands to %d bytes", tag, size)
	}
	expanded := make([]byte, size)
	if err := statusError("AudioFormatGetProperty(ChannelLayout)",
		api.formatProperty(property, 4, unsafe.Pointer(&specifier), &size, unsafe.Pointer(&expanded[0]))); err != nil {
		return nil, fmt.Errorf("CoreAudio channel layout tag %#x: %w", tag, err)
	}
	// The expanded layout lists the channels but keeps the tag it came from.
	// Mark it as described so decodeLayout reads the descriptions.
	expanded = expanded[:min(int(size), len(expanded))]
	binary.NativeEndian.PutUint32(expanded, useDescriptions)
	return expanded, nil
}

// PlaybackLayout reports the preferred channel layout of the output
// identified by a [PlaybackDevice.UID], or of the system default when uid is
// empty. Pass a layout with more than two channels to [OpenPlaybackDevice] to
// play those channels.
func PlaybackLayout(ctx context.Context, uid string) (audio.Layout, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api, err := loadNative()
	if err != nil {
		return nil, err
	}
	id := api.defaultPlaybackID()
	if uid != "" {
		ids, err := api.deviceIDs()
		if err != nil {
			return nil, err
		}
		id = 0
		for _, candidate := range ids {
			if api.objectString(candidate, deviceUID) == uid {
				id = candidate
				break
			}
		}
	}
	if id == 0 {
		return nil, fmt.Errorf("CoreAudio output UID %q was not found", uid)
	}
	address := objectPropertyAddress{selector: preferredLayout, scope: scopeOutput}
	var size uint32
	if err := statusError("AudioObjectGetPropertyDataSize(PreferredChannelLayout)",
		api.objectDataSize(id, &address, 0, nil, &size)); err != nil {
		return nil, err
	}
	if size < layoutHeader {
		return nil, fmt.Errorf("CoreAudio channel layout has %d bytes", size)
	}
	data := make([]byte, size)
	if err := statusError("AudioObjectGetPropertyData(PreferredChannelLayout)",
		api.objectData(id, &address, 0, nil, &size, unsafe.Pointer(&data[0]))); err != nil {
		return nil, err
	}
	expanded, err := api.expandLayout(data[:min(int(size), len(data))])
	if err != nil {
		return nil, err
	}
	return decodeLayout(expanded)
}
