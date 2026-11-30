//go:build !ios

// Package coreaudio plays PCM through macOS audio output devices.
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
	defaultBlockFrames  = 512
	defaultQueueBuffers = 4
	maxBlockFrames      = 16384
	maxQueueBuffers     = 32
	runLoopInterval     = 25 * time.Millisecond
)

// PlaybackOptions controls buffering. Zero fields select 512 frames per block
// and four native buffers.
type PlaybackOptions struct {
	BlockFrames  int
	QueueBuffers int
}

// Playback is a buffered sink for planar float32 PCM. CoreAudio converts the
// queue's input format to the format of the selected system output device.
type Playback struct {
	api      *nativeAPI
	format   audio.Format
	block    int
	ctx      context.Context
	cancel   context.CancelCauseFunc
	gate     chan struct{}
	free     chan *audioQueueBuffer
	done     chan struct{}
	closeErr error // Published by closing done.

	// gate serializes operations that access the queue after initialization.
	queue   uintptr
	started bool
}

var (
	_ audio.Sink[float32] = (*Playback)(nil)
	_ audio.BlockSizeHint = (*Playback)(nil)

	nextOutputID atomic.Uintptr
	outputs      sync.Map // uintptr callback token to *Playback
)

// OpenPlayback prepares a mono or stereo float32 queue for the macOS default
// output device. Playback starts with the first nonempty write. Canceling ctx
// aborts playback and releases the native queue. A nil context returns [audio.ErrNilContext].
func OpenPlayback(ctx context.Context, format audio.Format, options PlaybackOptions) (*Playback, error) {
	return OpenPlaybackDevice(ctx, format, options, "")
}

// OpenPlaybackDevice opens the output identified by a [PlaybackDevice.UID].
// An empty UID selects the system default.
func OpenPlaybackDevice(
	ctx context.Context, format audio.Format, options PlaybackOptions, uid string,
) (*Playback, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if strings.ContainsRune(uid, 0) {
		return nil, errors.New("CoreAudio playback device UID contains NUL")
	}
	if err := audio.ValidateFormat[float32](format); err != nil {
		return nil, err
	}
	if !slices.Equal(format.Layout, audio.Layout{audio.Mono}) &&
		!slices.Equal(format.Layout, audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		}) {
		return nil, fmt.Errorf("%w: CoreAudio playback requires mono or front-left/front-right stereo", audio.ErrFormat)
	}
	if options.BlockFrames == 0 {
		options.BlockFrames = defaultBlockFrames
	}
	if options.QueueBuffers == 0 {
		options.QueueBuffers = defaultQueueBuffers
	}
	if options.BlockFrames < 1 || options.BlockFrames > maxBlockFrames ||
		options.QueueBuffers < 1 || options.QueueBuffers > maxQueueBuffers {
		return nil, fmt.Errorf(
			"CoreAudio buffering requires 1 to %d frames per block and 1 to %d buffers",
			maxBlockFrames,
			maxQueueBuffers,
		)
	}

	if uid != "" {
		devices, err := PlaybackDevices(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(devices, func(device PlaybackDevice) bool { return device.UID == uid }) {
			return nil, fmt.Errorf("CoreAudio output UID %q was not found", uid)
		}
	}
	api, err := loadNative()
	if err != nil {
		return nil, err
	}
	playbackCtx, cancel := context.WithCancelCause(ctx)
	p := &Playback{
		api:    api,
		format: format.Clone(),
		block:  options.BlockFrames,
		ctx:    playbackCtx,
		cancel: cancel,
		gate:   make(chan struct{}, 1),
		free:   make(chan *audioQueueBuffer, options.QueueBuffers),
		done:   make(chan struct{}),
	}
	p.unlock()

	ready := make(chan error, 1)
	go p.run(ready, uid)
	if err := <-ready; err != nil {
		cancel(err)
		<-p.done
		return nil, err
	}
	if err := context.Cause(playbackCtx); err != nil {
		<-p.done
		return nil, err
	}
	return p, nil
}

func (p *Playback) run(ready chan<- error, uid string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(p.done)

	mode := p.api.createString(0, "kCFRunLoopDefaultMode", cfUTF8)
	if mode == 0 {
		ready <- errors.New("CoreAudio could not create a run loop mode")
		return
	}
	defer p.api.release(mode)

	id := nextOutputID.Add(1)
	outputs.Store(id, p)
	defer outputs.Delete(id)

	bytesPerFrame := uint32(len(p.format.Layout) * 4)
	description := audioDescription{
		rate:             float64(p.format.RateHz),
		format:           linearPCM,
		flags:            floatPacked,
		bytesPerPacket:   bytesPerFrame,
		framesPerPacket:  1,
		bytesPerFrame:    bytesPerFrame,
		channelsPerFrame: uint32(len(p.format.Layout)),
		bitsPerChannel:   32,
	}
	var queue uintptr
	if err := statusError("AudioQueueNewOutput", p.api.newOutput(
		&description, p.api.callback, id, p.api.currentRunLoop(), mode, 0, &queue,
	)); err != nil {
		ready <- err
		return
	}
	p.queue = queue
	defer func() {
		// Cancellation releases any write or drain waiting on the queue.
		<-p.gate
		p.closeErr = statusError("AudioQueueDispose", p.api.dispose(queue, 1))
		p.unlock()
	}()

	if uid != "" {
		if err := p.setDevice(uid); err != nil {
			ready <- err
			return
		}
	}

	bufferBytes := bytesPerFrame * uint32(p.block)
	for range cap(p.free) {
		var buffer *audioQueueBuffer
		if err := statusError("AudioQueueAllocateBuffer", p.api.allocate(queue, bufferBytes, &buffer)); err != nil {
			ready <- err
			return
		}
		if buffer == nil || buffer.data == nil || buffer.capacity < bufferBytes {
			ready <- errors.New("CoreAudio returned an invalid playback buffer")
			return
		}
		p.free <- buffer
	}

	ready <- nil
	for p.ctx.Err() == nil {
		if p.api.runInMode(mode, runLoopInterval.Seconds(), 0) == cfRunFinished {
			// An idle queue can have no sources in the run loop yet.
			timer := time.NewTimer(runLoopInterval)
			select {
			case <-p.ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}
}

func (p *Playback) setDevice(uid string) error {
	value := p.api.createString(0, uid, cfUTF8)
	if value == 0 {
		return fmt.Errorf("CoreAudio could not encode playback device UID %q", uid)
	}
	defer p.api.release(value)

	return statusError("AudioQueueSetProperty(CurrentDevice)", p.api.setProperty(
		p.queue, currentDevice, &value, uint32(unsafe.Sizeof(value)),
	))
}

func returnOutputBuffer(id, _ uintptr, buffer *audioQueueBuffer) {
	if value, ok := outputs.Load(id); ok {
		p := value.(*Playback)
		select {
		case p.free <- buffer:
		default:
		}
	}
}

// PCMFormat reports the input format accepted by the AudioQueue.
func (p *Playback) PCMFormat() audio.Format { return p.format.Clone() }

// PreferredBlockFrames reports the capacity of one native queue buffer.
func (p *Playback) PreferredBlockFrames() int { return p.block }

// WriteFrames copies PCM to the native queue, waiting for space when needed.
func (p *Playback) WriteFrames(src audio.Buffer[float32]) (int, error) {
	if err := context.Cause(p.ctx); err != nil {
		return 0, err
	}
	if len(src) != len(p.format.Layout) {
		return 0, fmt.Errorf(
			"%w: CoreAudio received %d planes, expected %d",
			audio.ErrFormat,
			len(src),
			len(p.format.Layout),
		)
	}
	frames := len(src[0])
	for _, plane := range src[1:] {
		if len(plane) != frames {
			return 0, fmt.Errorf("%w: CoreAudio requires equal-length planes", audio.ErrFormat)
		}
	}
	if frames == 0 {
		return 0, nil
	}

	if err := p.lock(); err != nil {
		return 0, err
	}
	defer p.unlock()

	for written := 0; ; {
		n, err := p.writeBlock(src, written, min(p.block, frames-written))
		written += n
		if err != nil || written == frames {
			return written, err
		}
	}
}

func (p *Playback) writeBlock(src audio.Buffer[float32], offset, frames int) (int, error) {
	var buffer *audioQueueBuffer
	select {
	case <-p.ctx.Done():
		return 0, context.Cause(p.ctx)
	case buffer = <-p.free:
	}
	if err := context.Cause(p.ctx); err != nil {
		return 0, err
	}

	samples := unsafe.Slice(buffer.data, frames*len(src))
	for channel, plane := range src {
		for frame, sample := range plane[offset : offset+frames] {
			samples[frame*len(src)+channel] = sample
		}
	}
	buffer.size = uint32(len(samples) * 4)
	if err := statusError("AudioQueueEnqueueBuffer", p.api.enqueue(p.queue, buffer, 0, 0)); err != nil {
		p.cancel(err)
		return 0, err
	}
	if !p.started {
		if err := statusError("AudioQueueStart", p.api.start(p.queue, 0)); err != nil {
			p.cancel(err)
			return frames, err
		}
		p.started = true
	}
	return frames, nil
}

// Drain waits until AudioQueue plays all accepted frames and stops. Writes can
// resume afterward. Canceling the playback context interrupts this wait.
func (p *Playback) Drain() error {
	if err := p.lock(); err != nil {
		return err
	}
	defer p.unlock()

	if !p.started {
		return nil
	}
	if err := statusError("AudioQueueStop", p.api.stop(p.queue, 0)); err != nil {
		p.cancel(err)
		return err
	}

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		if err := context.Cause(p.ctx); err != nil {
			return err
		}
		// Buffer callbacks return reusable input memory before downstream
		// conversion and hardware playback have necessarily finished.
		if len(p.free) == cap(p.free) {
			var running uint32
			size := uint32(4)
			if err := statusError(
				"AudioQueueGetProperty(IsRunning)",
				p.api.getProperty(p.queue, isRunning, &running, &size),
			); err != nil {
				p.cancel(err)
				return err
			}
			if running == 0 {
				p.started = false
				return nil
			}
		}
		select {
		case <-p.ctx.Done():
			return context.Cause(p.ctx)
		case <-ticker.C:
		}
	}
}

// Close aborts playback and releases its native resources. It is safe to call
// Close concurrently with a blocked write or drain.
func (p *Playback) Close() error {
	p.cancel(os.ErrClosed)
	<-p.done
	return p.closeErr
}

func (p *Playback) lock() error {
	select {
	case <-p.ctx.Done():
		return context.Cause(p.ctx)
	case <-p.gate:
	}
	if err := context.Cause(p.ctx); err != nil {
		p.unlock()
		return err
	}
	return nil
}

func (p *Playback) unlock() { p.gate <- struct{}{} }
