//go:build !ios

package coreaudio

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	linearPCM     = 0x6c70636d // 'lpcm'
	floatPacked   = 1<<0 | 1<<3
	isRunning     = 0x6171726e // 'aqrn'
	cfUTF8        = 0x08000100
	cfRunFinished = 1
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

// audioQueueBuffer mirrors the prefix of AudioQueueBuffer. CoreAudio owns the
// buffer and its sample storage until AudioQueueDispose returns.
type audioQueueBuffer struct {
	capacity uint32
	data     *float32
	size     uint32
}

type nativeAPI struct {
	newOutput   func(*audioDescription, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32
	dispose     func(uintptr, uint8) int32
	allocate    func(uintptr, uint32, **audioQueueBuffer) int32
	enqueue     func(uintptr, *audioQueueBuffer, uint32, uintptr) int32
	start       func(uintptr, uintptr) int32
	stop        func(uintptr, uint8) int32
	getProperty func(uintptr, uint32, *uint32, *uint32) int32

	currentRunLoop func() uintptr
	runInMode      func(uintptr, float64, uint8) int32
	createString   func(uintptr, string, uint32) uintptr
	release        func(uintptr)
	callback       uintptr
}

type nativeSymbol struct {
	name string
	dest any
}

var loadNative = sync.OnceValues(func() (*nativeAPI, error) {
	api := &nativeAPI{}
	audioToolbox, err := loadFramework("AudioToolbox", []nativeSymbol{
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
			"AudioQueueGetProperty",
			&api.getProperty,
		},
	})
	if err != nil {
		return nil, err
	}
	_, err = loadFramework("CoreFoundation", []nativeSymbol{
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
			"CFRelease",
			&api.release,
		},
	})
	if err != nil {
		_ = purego.Dlclose(audioToolbox)
		return nil, err
	}
	// The framework handles and this callback stay valid for the process.
	api.callback = purego.NewCallback(returnOutputBuffer)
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

// StatusError reports an error returned by AudioQueue Services.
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
