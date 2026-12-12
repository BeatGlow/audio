//go:build !ios

package coreaudio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

const (
	defaultCaptureBlock = time.Second / 50 // One native buffer.
	defaultCaptureQueue = 150 * time.Millisecond
	captureBuffers      = 4
)

// CaptureSample is the sample type of a [Capture]: int16 with 16 valid bits,
// int32 with 32 valid bits, or float32.
type CaptureSample interface{ ~int16 | ~int32 | ~float32 }

// CaptureOptions selects the recording format and buffering. Zero fields take
// defaults: the device nominal rate, mono for a one-channel device and stereo
// otherwise, and the natural encoding of the sample type.
type CaptureOptions struct {
	Format audio.Format
	// Queue is how much recorded audio waits for the reader before the
	// oldest frames are dropped. Zero selects 150 ms.
	Queue time.Duration
}

// Capture records PCM from a CoreAudio input through an AudioQueue.
//
// The queue keeps recording while nobody reads. Recorded buffers go into a
// bounded queue; when it is full the oldest frames are discarded and counted
// by [Capture.Dropped], so a read returns the newest audio and never fails
// with an overrun. Reads must not run concurrently with each other.
//
// Semantics relied on, from Apple's Audio Queue Services Programming Guide
// ("Recording Audio") and the AudioToolbox header AudioQueue.h: the queue
// converts from the device format to the format given to AudioQueueNewInput;
// the callback runs on the run loop passed to it; the callback owns the
// buffer until it re-enqueues it with AudioQueueEnqueueBuffer;
// AudioQueueStart begins recording; and AudioQueueStop with immediate set
// stops synchronously, after which AudioQueueDispose releases the buffers.
type Capture[T CaptureSample] struct {
	api      *nativeAPI
	format   audio.Format
	queue    *frameQueue[T]
	ctx      context.Context
	cancel   context.CancelCauseFunc
	done     chan struct{}
	closeErr error // Published by closing done.
	native   uintptr
}

var (
	_ audio.Source[float32]        = (*Capture[float32])(nil)
	_ audio.ContextSource[int16]   = (*Capture[int16])(nil)
	_ audio.ContextSource[float32] = (*Capture[float32])(nil)

	nextInputID atomic.Uintptr
	inputs      sync.Map // uintptr callback token to the capture's buffer receiver
)

type bufferReceiver interface{ receive(*audioQueueBuffer) }

// validateCaptureFormat accepts the formats the input queue can record.
func validateCaptureFormat[T CaptureSample](format audio.Format) error {
	if err := validateQueueEncoding[T](format); err != nil {
		return err
	}
	if _, ok := any(*new(T)).(int32); ok && format.Encoding.Bits != 32 {
		return fmt.Errorf("%w: CoreAudio int32 capture requires 32 bits, got %d", audio.ErrFormat, format.Encoding.Bits)
	}
	if !slices.Equal(format.Layout, audio.MonoLayout) && !slices.Equal(format.Layout, audio.StereoLayout) {
		return fmt.Errorf("%w: CoreAudio capture requires mono or front-left/front-right stereo", audio.ErrFormat)
	}
	return nil
}

// OpenCapture opens the system default input. See [OpenCaptureDevice].
func OpenCapture[T CaptureSample](ctx context.Context, options CaptureOptions) (*Capture[T], error) {
	return OpenCaptureDevice[T](ctx, "", options)
}

// OpenCaptureDevice opens the input identified by a [CaptureDevice.UID] and
// starts recording. An empty UID selects the system default. The device may
// need microphone permission, which macOS grants per application; without it
// the queue can run and deliver silence or nothing. ctx bounds only the open.
func OpenCaptureDevice[T CaptureSample](ctx context.Context, uid string, options CaptureOptions) (*Capture[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if strings.ContainsRune(uid, 0) {
		return nil, errors.New("CoreAudio capture device UID contains NUL")
	}
	if options.Queue < 0 {
		return nil, errors.New("CoreAudio capture queue duration is negative")
	}
	api, err := loadNative()
	if err != nil {
		return nil, err
	}

	var id uint32
	if uid != "" {
		devices, err := CaptureDevices(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(devices, func(device CaptureDevice) bool { return device.UID == uid }) {
			return nil, fmt.Errorf("CoreAudio input UID %q was not found", uid)
		}
		id = api.deviceByUID(uid)
	} else if id = api.defaultCaptureID(); id == 0 {
		return nil, errors.New("CoreAudio has no default input")
	}

	format := options.Format.Clone()
	deviceRate, deviceChannels := api.inputDefaults(id)
	if format.RateHz == 0 {
		format.RateHz = int(deviceRate + 0.5)
	}
	if len(format.Layout) == 0 {
		format.Layout = audio.StereoLayout
		if deviceChannels == 1 {
			format.Layout = audio.MonoLayout
		}
	}
	if format.Encoding == (audio.Encoding{}) {
		format.Encoding = audio.NaturalEncoding[T]()
	}
	if err := validateCaptureFormat[T](format); err != nil {
		return nil, err
	}

	description := queueDescription[T](format)
	block := max(int(float64(format.RateHz)*defaultCaptureBlock.Seconds()), 1)
	queueDuration := options.Queue
	if queueDuration == 0 {
		queueDuration = defaultCaptureQueue
	}
	// The bounded queue holds at least two native buffers so a callback never
	// drops frames while the reader waits for the first one.
	capacity := max(int(float64(format.RateHz)*queueDuration.Seconds()), 2*block)

	captureCtx, cancel := context.WithCancelCause(context.Background())
	c := &Capture[T]{
		api:    api,
		format: format,
		queue:  newFrameQueue[T](len(format.Layout), capacity),
		ctx:    captureCtx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	ready := make(chan error, 1)
	go c.run(ready, uid, description, block)
	select {
	case err := <-ready:
		if err != nil {
			cancel(err)
			<-c.done
			return nil, err
		}
	case <-ctx.Done():
		cancel(context.Cause(ctx))
		<-c.done
		return nil, context.Cause(ctx)
	}
	return c, nil
}

func (c *Capture[T]) run(ready chan<- error, uid string, description audioDescription, block int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.done)

	mode := c.api.createString(0, "kCFRunLoopDefaultMode", cfUTF8)
	if mode == 0 {
		ready <- errors.New("CoreAudio could not create a run loop mode")
		return
	}
	defer c.api.release(mode)

	id := nextInputID.Add(1)
	inputs.Store(id, c)
	defer inputs.Delete(id)

	var native uintptr
	if err := statusError("AudioQueueNewInput", c.api.newInput(
		&description, c.api.inputCallback, id, c.api.currentRunLoop(), mode, 0, &native,
	)); err != nil {
		ready <- err
		return
	}
	c.native = native
	defer func() {
		// Immediate stop is synchronous, so no callback runs after it.
		_ = c.api.stop(native, 1)
		c.closeErr = statusError("AudioQueueDispose", c.api.dispose(native, 1))
		cause := context.Cause(c.ctx)
		if errors.Is(cause, os.ErrClosed) {
			cause = nil // Reads then return io.EOF.
		}
		c.queue.close(cause)
	}()

	if uid != "" {
		value := c.api.createString(0, uid, cfUTF8)
		if value == 0 {
			ready <- fmt.Errorf("CoreAudio could not encode capture device UID %q", uid)
			return
		}
		status := c.api.setProperty(native, currentDevice, &value, uint32(unsafe.Sizeof(value)))
		c.api.release(value)
		if err := statusError("AudioQueueSetProperty(CurrentDevice)", status); err != nil {
			ready <- err
			return
		}
	}

	bufferBytes := description.bytesPerFrame * uint32(block)
	for range captureBuffers {
		var buffer *audioQueueBuffer
		if err := statusError("AudioQueueAllocateBuffer", c.api.allocate(native, bufferBytes, &buffer)); err != nil {
			ready <- err
			return
		}
		if buffer == nil || buffer.data == nil || buffer.capacity < bufferBytes {
			ready <- errors.New("CoreAudio returned an invalid capture buffer")
			return
		}
		if err := statusError("AudioQueueEnqueueBuffer", c.api.enqueue(native, buffer, 0, 0)); err != nil {
			ready <- err
			return
		}
	}
	if err := statusError("AudioQueueStart", c.api.start(native, 0)); err != nil {
		ready <- err
		return
	}

	ready <- nil
	for c.ctx.Err() == nil {
		if c.api.runInMode(mode, runLoopInterval.Seconds(), 0) == cfRunFinished {
			timer := time.NewTimer(runLoopInterval)
			select {
			case <-c.ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}
}

func receiveInputBuffer(id, _ uintptr, buffer *audioQueueBuffer, _ uintptr, _ uint32, _ uintptr) {
	if value, ok := inputs.Load(id); ok {
		value.(bufferReceiver).receive(buffer)
	}
}

// receive runs on the run loop thread: it copies the recorded samples out and
// hands the buffer back to the queue.
func (c *Capture[T]) receive(buffer *audioQueueBuffer) {
	if c.ctx.Err() != nil {
		return
	}
	if buffer.size > 0 && buffer.data != nil {
		c.queue.push(unsafe.Slice((*T)(buffer.data), int(buffer.size)/int(unsafe.Sizeof(*new(T)))))
	}
	if err := statusError("AudioQueueEnqueueBuffer", c.api.enqueue(c.native, buffer, 0, 0)); err != nil {
		c.cancel(err)
	}
}

// PCMFormat reports the format of the frames ReadFrames returns. It is the
// format given to the AudioQueue, which converts from the device format.
func (c *Capture[T]) PCMFormat() audio.Format { return c.format.Clone() }

// ReadFrames reads recorded frames into dst, blocking until at least one is
// available. After Close it returns [io.EOF].
func (c *Capture[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return c.queue.read(context.Background(), dst)
}

// ReadFramesContext is ReadFrames that also returns context.Cause(ctx) when
// ctx ends.
func (c *Capture[T]) ReadFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, audio.ErrNilContext
	}
	return c.queue.read(ctx, dst)
}

// Dropped reports the frames discarded so far because the reader fell behind.
func (c *Capture[T]) Dropped() int64 { return c.queue.droppedFrames() }

// Close stops recording, disposes of the AudioQueue and wakes a blocked read,
// which returns [io.EOF]. It is safe to call more than once.
func (c *Capture[T]) Close() error {
	c.cancel(os.ErrClosed)
	<-c.done
	return c.closeErr
}
