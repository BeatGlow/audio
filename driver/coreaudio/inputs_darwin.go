//go:build !ios

package coreaudio

import (
	"context"
	"unsafe"

	"github.com/BeatGlow/audio"
)

const (
	scopeInput   = 0x696e7074 // 'inpt'
	defaultInput = 0x64496e20 // 'dIn ', kAudioHardwarePropertyDefaultInputDevice
	streamLayout = 0x736c6179 // 'slay', kAudioDevicePropertyStreamConfiguration
)

// CaptureDevice describes a CoreAudio input.
type CaptureDevice struct {
	UID     string // Pass to [OpenCaptureDevice].
	Name    string
	Default bool
}

// CaptureDevices lists the CoreAudio devices with input streams.
func CaptureDevices(ctx context.Context) ([]CaptureDevice, error) {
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

	defaultID := api.defaultCaptureID()
	streams := objectPropertyAddress{selector: deviceStreams, scope: scopeInput}
	var devices []CaptureDevice
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var streamSize uint32
		if status := api.objectDataSize(id, &streams, 0, nil, &streamSize); status != 0 || streamSize == 0 {
			continue
		}
		if uid := api.objectString(id, deviceUID); uid != "" {
			devices = append(devices, CaptureDevice{
				UID:     uid,
				Name:    api.objectString(id, objectName),
				Default: id == defaultID,
			})
		}
	}
	return devices, ctx.Err()
}

func (a *nativeAPI) defaultCaptureID() uint32 {
	address := objectPropertyAddress{selector: defaultInput, scope: scopeGlobal}
	var id uint32
	size := uint32(unsafe.Sizeof(id))
	if status := a.objectData(systemObject, &address, 0, nil, &size, unsafe.Pointer(&id)); status != 0 {
		return 0
	}
	return id
}

// deviceByUID translates a device UID to its audio object, or 0.
func (a *nativeAPI) deviceByUID(uid string) uint32 {
	value := a.createString(0, uid, cfUTF8)
	if value == 0 {
		return 0
	}
	defer a.release(value)
	var id uint32
	address := objectPropertyAddress{selector: translateUID, scope: scopeGlobal}
	size := uint32(unsafe.Sizeof(id))
	if status := a.objectData(
		systemObject, &address, uint32(unsafe.Sizeof(value)), unsafe.Pointer(&value), &size, unsafe.Pointer(&id),
	); status != 0 {
		return 0
	}
	return id
}

// inputDefaults reads the nominal sample rate and the total input channel
// count of the device, from kAudioDevicePropertyNominalSampleRate and the
// input-scope AudioBufferList of kAudioDevicePropertyStreamConfiguration. A
// value that cannot be read is 0.
func (a *nativeAPI) inputDefaults(id uint32) (rate float64, channels int) {
	if id == 0 {
		return 0, 0
	}
	address := objectPropertyAddress{selector: nominalRate, scope: scopeGlobal}
	size := uint32(unsafe.Sizeof(rate))
	if status := a.objectData(id, &address, 0, nil, &size, unsafe.Pointer(&rate)); status != 0 {
		rate = 0
	}

	address = objectPropertyAddress{selector: streamLayout, scope: scopeInput}
	var listSize uint32
	if status := a.objectDataSize(id, &address, 0, nil, &listSize); status != 0 || listSize < 8 {
		return rate, 0
	}
	list := make([]uint64, (listSize+7)/8) // Keeps the 8-byte alignment of AudioBufferList.
	if status := a.objectData(id, &address, 0, nil, &listSize, unsafe.Pointer(&list[0])); status != 0 {
		return rate, 0
	}
	return rate, bufferListChannels(unsafe.Slice((*byte)(unsafe.Pointer(&list[0])), listSize))
}

// bufferListChannels sums mNumberChannels over an AudioBufferList image: a
// UInt32 count, four bytes of padding, then 16-byte AudioBuffer entries of
// mNumberChannels, mDataByteSize and a pointer.
func bufferListChannels(raw []byte) int {
	if len(raw) < 8 {
		return 0
	}
	count := int(*(*uint32)(unsafe.Pointer(&raw[0])))
	total := 0
	for i := 0; i < count && 8+16*i+4 <= len(raw); i++ {
		total += int(*(*uint32)(unsafe.Pointer(&raw[8+16*i])))
	}
	return total
}
