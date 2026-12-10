//go:build !ios

package coreaudio

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"unsafe"

	"github.com/BeatGlow/audio"
)

const (
	systemObject  = 1
	scopeGlobal   = 0x676c6f62 // 'glob'
	scopeOutput   = 0x6f757470 // 'outp'
	deviceList    = 0x64657623 // 'dev#'
	defaultOutput = 0x644f7574 // 'dOut'
	deviceStreams = 0x73746d23 // 'stm#'
	deviceUID     = 0x75696420 // 'uid '
	objectName    = 0x6c6e616d // 'lnam'
)

type objectPropertyAddress struct {
	selector uint32
	scope    uint32
	_        uint32 // Zero selects the main element.
}

// PlaybackDevice describes a CoreAudio output.
type PlaybackDevice struct {
	UID     string // Pass to [OpenPlaybackDevice].
	Name    string
	Default bool
}

// PlaybackDevices lists the CoreAudio devices with output streams.
func PlaybackDevices(ctx context.Context) ([]PlaybackDevice, error) {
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
	ids, err := api.deviceIDs()
	if err != nil {
		return nil, err
	}

	defaultID := api.defaultPlaybackID()
	streams := objectPropertyAddress{selector: deviceStreams, scope: scopeOutput}
	var devices []PlaybackDevice
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var streamSize uint32
		if status := api.objectDataSize(id, &streams, 0, nil, &streamSize); status != 0 || streamSize == 0 {
			continue
		}
		if uid := api.objectString(id, deviceUID); uid != "" {
			devices = append(devices, PlaybackDevice{
				UID:     uid,
				Name:    api.objectString(id, objectName),
				Default: id == defaultID,
			})
		}
	}
	return devices, ctx.Err()
}

// deviceIDs lists the audio objects of all devices.
func (a *nativeAPI) deviceIDs() ([]uint32, error) {
	address := objectPropertyAddress{selector: deviceList, scope: scopeGlobal}
	var size uint32
	if err := statusError("AudioObjectGetPropertyDataSize(Devices)",
		a.objectDataSize(systemObject, &address, 0, nil, &size)); err != nil {
		return nil, err
	}
	if size == 0 {
		return nil, nil
	}
	const idSize = uint32(unsafe.Sizeof(uint32(0)))
	if size%idSize != 0 {
		return nil, fmt.Errorf("CoreAudio returned an invalid device list size %d", size)
	}
	ids := make([]uint32, size/idSize)
	if err := statusError("AudioObjectGetPropertyData(Devices)",
		a.objectData(systemObject, &address, 0, nil, &size, unsafe.Pointer(&ids[0]))); err != nil {
		return nil, err
	}
	if size%idSize != 0 || size/idSize > uint32(len(ids)) {
		return nil, fmt.Errorf("CoreAudio returned an invalid device list size %d", size)
	}
	return ids[:size/idSize], nil
}

func (a *nativeAPI) defaultPlaybackID() uint32 {
	address := objectPropertyAddress{selector: defaultOutput, scope: scopeGlobal}
	var id uint32
	size := uint32(unsafe.Sizeof(id))
	if status := a.objectData(systemObject, &address, 0, nil, &size, unsafe.Pointer(&id)); status != 0 {
		return 0
	}
	return id
}

func (a *nativeAPI) objectString(id, selector uint32) string {
	address := objectPropertyAddress{selector: selector, scope: scopeGlobal}
	var value uintptr
	size := uint32(unsafe.Sizeof(value))
	if status := a.objectData(id, &address, 0, nil, &size, unsafe.Pointer(&value)); status != 0 || value == 0 {
		return ""
	}
	defer a.release(value)

	maxBytes := a.maxStringSize(a.stringLength(value), cfUTF8)
	if maxBytes < 0 || maxBytes == math.MaxInt {
		return ""
	}
	buffer := make([]byte, maxBytes+1)
	if a.stringCString(value, &buffer[0], len(buffer), cfUTF8) == 0 {
		return ""
	}
	text, _, _ := bytes.Cut(buffer, []byte{0})
	return string(text)
}
