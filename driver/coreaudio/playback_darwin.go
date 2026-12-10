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

// PlaybackSample is the sample type of a [Playback] queue: int16 with 16 valid
// bits, int32 with 24 or 32 valid bits, or float32.
type PlaybackSample interface{ ~int16 | ~int32 | ~float32 }

// Playback is a buffered sink for planar PCM. CoreAudio converts the queue's
// input format to the format of the selected system output device.
type Playback[T PlaybackSample] struct {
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
	_ audio.Sink[float32] = (*Playback[float32])(nil)
	_ audio.Sink[int16]   = (*Playback[int16])(nil)
	_ audio.Sink[int32]   = (*Playback[int32])(nil)
	_ audio.BlockSizeHint = (*Playback[float32])(nil)

	nextOutputID atomic.Uintptr
	outputs      sync.Map // uintptr callback token to the queue's buffer returner
)

// bufferReturner is implemented by every Playback instantiation.
type bufferReturner interface{ returnBuffer(*audioQueueBuffer) }

// queueDescription returns the AudioStreamBasicDescription of the queue input
// for a validated format. Integer samples are signed and native-endian. A
// 24-bit encoding in int32 is low-aligned in a 32-bit container.
func queueDescription[T PlaybackSample](format audio.Format) audioDescription {
	size := uint32(unsafe.Sizeof(*new(T)))
	flags := uint32(floatPacked)
	if format.Encoding.Kind != audio.FloatPCM {
		flags = signedPacked
		if format.Encoding.Bits == 24 {
			flags = signedInteger
		}
	}
	bytesPerFrame := uint32(len(format.Layout)) * size
	return audioDescription{
		rate:             float64(format.RateHz),
		format:           linearPCM,
		flags:            flags,
		bytesPerPacket:   bytesPerFrame,
		framesPerPacket:  1,
		bytesPerFrame:    bytesPerFrame,
		channelsPerFrame: uint32(len(format.Layout)),
		bitsPerChannel:   uint32(format.Encoding.Bits),
	}
}

// validateQueueEncoding accepts the encodings the queue can describe.
func validateQueueEncoding[T PlaybackSample](format audio.Format) error {
	if err := audio.ValidateFormat[T](format); err != nil {
		return err
	}
	bits := format.Encoding.Bits
	switch any(*new(T)).(type) {
	case int16:
		if bits != 16 {
			return fmt.Errorf("%w: CoreAudio int16 playback requires 16 bits, got %d", audio.ErrFormat, bits)
		}
	case int32:
		if bits != 24 && bits != 32 {
			return fmt.Errorf("%w: CoreAudio int32 playback requires 24 or 32 bits, got %d", audio.ErrFormat, bits)
		}
	}
	return nil
}

// OpenPlayback prepares a queue for the macOS default output device. T selects
// the sample type: int16 for 16-bit signed PCM, int32 for 24 or 32 valid bits
// (24 is right-justified in the 32-bit word, as [audio.Encoding] declares), and
// float32 for 32-bit float PCM.
// The layout is mono, front-left/front-right stereo, or more channels with
// CoreAudio channel labels, such as a layout from [PlaybackLayout]. CoreAudio
// mixes channels the device lacks into the ones it has. Playback starts with the first nonempty write. Canceling ctx
// aborts playback and releases the native queue. A nil context returns [audio.ErrNilContext].
func OpenPlayback[T PlaybackSample](
	ctx context.Context, format audio.Format, options PlaybackOptions,
) (*Playback[T], error) {
	return OpenPlaybackDevice[T](ctx, format, options, "")
}

// OpenPlaybackDevice opens the output identified by a [PlaybackDevice.UID].
// An empty UID selects the system default.
func OpenPlaybackDevice[T PlaybackSample](
	ctx context.Context, format audio.Format, options PlaybackOptions, uid string,
) (*Playback[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if strings.ContainsRune(uid, 0) {
		return nil, errors.New("CoreAudio playback device UID contains NUL")
	}
	if err := validateQueueEncoding[T](format); err != nil {
		return nil, err
	}
	var channelLayout []byte
	if len(format.Layout) > 2 {
		var err error
		if channelLayout, err = encodeLayout(format.Layout); err != nil {
			return nil, err
		}
	} else if !slices.Equal(format.Layout, audio.Layout{audio.Mono}) &&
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
	p := &Playback[T]{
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
	go p.run(ready, uid, channelLayout)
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

func (p *Playback[T]) run(ready chan<- error, uid string, channelLayout []byte) {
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

	description := queueDescription[T](p.format)
	bytesPerFrame := description.bytesPerFrame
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
	if channelLayout != nil {
		if err := statusError("AudioQueueSetProperty(ChannelLayout)", p.api.setData(
			queue, queueLayout, unsafe.Pointer(&channelLayout[0]), uint32(len(channelLayout)),
		)); err != nil {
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

func (p *Playback[T]) setDevice(uid string) error {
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
		value.(bufferReturner).returnBuffer(buffer)
	}
}

func (p *Playback[T]) returnBuffer(buffer *audioQueueBuffer) {
	select {
	case p.free <- buffer:
	default:
	}
}

// PCMFormat reports the input format accepted by the AudioQueue.
func (p *Playback[T]) PCMFormat() audio.Format { return p.format.Clone() }

// PreferredBlockFrames reports the capacity of one native queue buffer.
func (p *Playback[T]) PreferredBlockFrames() int { return p.block }

// WriteFrames copies PCM to the native queue, waiting for space when needed.
func (p *Playback[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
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

func (p *Playback[T]) writeBlock(src audio.Buffer[T], offset, frames int) (int, error) {
	var buffer *audioQueueBuffer
	select {
	case <-p.ctx.Done():
		return 0, context.Cause(p.ctx)
	case buffer = <-p.free:
	}
	if err := context.Cause(p.ctx); err != nil {
		return 0, err
	}

	samples := unsafe.Slice((*T)(buffer.data), frames*len(src))
	for channel, plane := range src {
		for frame, sample := range plane[offset : offset+frames] {
			samples[frame*len(src)+channel] = sample
		}
	}
	buffer.size = uint32(len(samples)) * uint32(unsafe.Sizeof(*new(T)))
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
func (p *Playback[T]) Drain() error {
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
func (p *Playback[T]) Close() error {
	p.cancel(os.ErrClosed)
	<-p.done
	return p.closeErr
}

func (p *Playback[T]) lock() error {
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

func (p *Playback[T]) unlock() { p.gate <- struct{}{} }
