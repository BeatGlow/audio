//go:build !ios

package coreaudio

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	linearPCM     = 0x6c70636d  // 'lpcm'
	floatPacked   = 1<<0 | 1<<3 // kAudioFormatFlagIsFloat | IsPacked
	signedInteger = 1 << 2      // kAudioFormatFlagIsSignedInteger
	signedPacked  = 1<<2 | 1<<3 // IsSignedInteger | IsPacked
	isRunning     = 0x6171726e  // 'aqrn'
	currentDevice = 0x61716364  // 'aqcd'
	cfUTF8        = 0x08000100

	sampleTimeValid = 1 << 0 // kAudioTimeStampSampleTimeValid
	cfRunFinished   = 1
)

// audioDescription mirrors AudioStreamBasicDescription.
type audioDescription struct {
	rate             float64
	format           uint32
	flags            uint32
	bytesPerPacket   uint32
	framesPerPacket  uint32
	bytesPerFrame    uint32
	channelsPerFrame uint32
	bitsPerChannel   uint32
	_                uint32 // Reserved by AudioStreamBasicDescription.
}

// audioTimeStamp mirrors AudioTimeStamp, including the 24 bytes of SMPTETime.
type audioTimeStamp struct {
	sampleTime float64
	_          uint64   // mHostTime
	_          float64  // mRateScalar
	_          uint64   // mWordClockTime
	_          [24]byte // mSMPTETime
	flags      uint32
	_          uint32 // mReserved
}

// audioQueueBuffer mirrors the prefix of AudioQueueBuffer. CoreAudio owns the
// buffer and its sample storage until AudioQueueDispose returns.
type audioQueueBuffer struct {
	capacity uint32
	data     unsafe.Pointer
	size     uint32
}

type nativeAPI struct {
	newInput    func(*audioDescription, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32
	newOutput   func(*audioDescription, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32
	dispose     func(uintptr, uint8) int32
	allocate    func(uintptr, uint32, **audioQueueBuffer) int32
	enqueue     func(uintptr, *audioQueueBuffer, uint32, uintptr) int32
	start       func(uintptr, uintptr) int32
	stop        func(uintptr, uint8) int32
	pause       func(uintptr) int32
	currentTime func(uintptr, uintptr, *audioTimeStamp, *uint8) int32
	getProperty func(uintptr, uint32, *uint32, *uint32) int32
	setProperty func(uintptr, uint32, *uintptr, uint32) int32
	setData     func(uintptr, uint32, unsafe.Pointer, uint32) int32

	// Offline rendering lets a queue produce samples in memory without a device.
	setOfflineFormat func(uintptr, *audioDescription, unsafe.Pointer) int32
	offlineRender    func(uintptr, *audioTimeStamp, *audioQueueBuffer, uint32) int32

	// AudioFormatGetPropertyInfo and AudioFormatGetProperty expand channel
	// layout tags and bitmaps to channel descriptions.
	formatPropertySize func(uint32, uint32, unsafe.Pointer, *uint32) int32
	formatProperty     func(uint32, uint32, unsafe.Pointer, *uint32, unsafe.Pointer) int32

	objectDataSize func(uint32, *objectPropertyAddress, uint32, unsafe.Pointer, *uint32) int32
	objectData     func(uint32, *objectPropertyAddress, uint32, unsafe.Pointer, *uint32, unsafe.Pointer) int32

	currentRunLoop func() uintptr
	runInMode      func(uintptr, float64, uint8) int32
	createString   func(uintptr, string, uint32) uintptr
	stringLength   func(uintptr) int
	maxStringSize  func(int, uint32) int
	stringCString  func(uintptr, *byte, int, uint32) uint8
	release        func(uintptr)
	callback       uintptr
	inputCallback  uintptr
}

type nativeSymbol struct {
	name string
	dest any
}

var loadNative = sync.OnceValues(func() (*nativeAPI, error) {
	api := &nativeAPI{}
	audioToolbox, err := loadFramework("AudioToolbox", []nativeSymbol{
		{
			"AudioQueueNewInput",
			&api.newInput,
		},
		{
			"AudioQueueNewOutput",
			&api.newOutput,
		},
		{
			"AudioQueueDispose",
			&api.dispose,
		},
		{
			"AudioQueueAllocateBuffer",
			&api.allocate,
		},
		{
			"AudioQueueEnqueueBuffer",
			&api.enqueue,
		},
		{
			"AudioQueueStart",
			&api.start,
		},
		{
			"AudioQueueStop",
			&api.stop,
		},
		{
			"AudioQueuePause",
			&api.pause,
		},
		{
			"AudioQueueGetCurrentTime",
			&api.currentTime,
		},
		{
			"AudioQueueGetProperty",
			&api.getProperty,
		},
		{
			"AudioQueueSetProperty",
			&api.setProperty,
		},
		{
			"AudioQueueSetProperty",
			&api.setData,
		},
		{
			"AudioQueueSetOfflineRenderFormat",
			&api.setOfflineFormat,
		},
		{
			"AudioQueueOfflineRender",
			&api.offlineRender,
		},
		{
			"AudioFormatGetPropertyInfo",
			&api.formatPropertySize,
		},
		{
			"AudioFormatGetProperty",
			&api.formatProperty,
		},
	})
	if err != nil {
		return nil, err
	}
	coreFoundation, err := loadFramework("CoreFoundation", []nativeSymbol{
		{
			"CFRunLoopGetCurrent",
			&api.currentRunLoop,
		},
		{
			"CFRunLoopRunInMode",
			&api.runInMode,
		},
		{
			"CFStringCreateWithCString",
			&api.createString,
		},
		{
			"CFStringGetLength",
			&api.stringLength,
		},
		{
			"CFStringGetMaximumSizeForEncoding",
			&api.maxStringSize,
		},
		{
			"CFStringGetCString",
			&api.stringCString,
		},
		{
			"CFRelease",
			&api.release,
		},
	})
	if err != nil {
		_ = purego.Dlclose(audioToolbox)
		return nil, err
	}
	_, err = loadFramework("CoreAudio", []nativeSymbol{
		{
			"AudioObjectGetPropertyDataSize",
			&api.objectDataSize,
		},
		{
			"AudioObjectGetPropertyData",
			&api.objectData,
		},
	})
	if err != nil {
		_ = purego.Dlclose(coreFoundation)
		_ = purego.Dlclose(audioToolbox)
		return nil, err
	}
	// The framework handles and this callback stay valid for the process.
	api.callback = purego.NewCallback(returnOutputBuffer)
	api.inputCallback = purego.NewCallback(receiveInputBuffer)
	return api, nil
})

func loadFramework(name string, symbols []nativeSymbol) (uintptr, error) {
	path := "/System/Library/Frameworks/" + name + ".framework/" + name
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return 0, fmt.Errorf("load %s: %w", name, err)
	}
	for _, symbol := range symbols {
		address, err := purego.Dlsym(handle, symbol.name)
		if err != nil {
			_ = purego.Dlclose(handle)
			return 0, fmt.Errorf("load %s from %s: %w", symbol.name, name, err)
		}
		purego.RegisterFunc(symbol.dest, address)
	}
	return handle, nil
}

// StatusError reports a native Core Audio error.
type StatusError struct {
	Operation string
	Status    int32
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("coreaudio: %s: status %d (%#08x)", e.Operation, e.Status, uint32(e.Status))
}

func statusError(operation string, status int32) error {
	if status == 0 {
		return nil
	}
	return &StatusError{
		Operation: operation,
		Status:    status,
	}
}
