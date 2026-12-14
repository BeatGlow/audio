//go:build !ios

// Package coreaudio plays PCM through macOS audio output devices.
//
// [Playback] also offers transport control: [Playback.Pause] and
// [Playback.Resume] stop and restart output without losing queued audio,
// [Playback.Drop] discards queued audio, and [Playback.Position] reports the
// frames heard so far.
package coreaudio

import (
	"context"
	"errors"
	"fmt"
	"math"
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
	defaultBlockFrames  = DefaultBlockFrames
	defaultQueueBuffers = 4
	maxBlockFrames      = MaxBlockFrames
	maxQueueBuffers     = MaxQueueBuffers
	runLoopInterval     = 25 * time.Millisecond
)

// Limits and defaults of [PlaybackOptions].
const (
	DefaultBlockFrames = 512
	MaxBlockFrames     = 16384
	MaxQueueBuffers    = 32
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
	writer   chan struct{} // Serializes WriteFrames and Drain; held across waits.
	free     chan *audioQueueBuffer
	done     chan struct{}
	closeErr error // Published by closing done.

	queued atomic.Int32  // Buffers handed to the native queue and not yet returned.
	gen    atomic.Uint64 // Drop generation; written under gate.

	// gate serializes native queue calls and the state below. It is never held
	// across a wait for a free buffer, a pause or a drain, except by Drop while
	// it waits for the native queue to return its buffers.
	queue   uintptr
	started bool          // The native queue was started and not yet stopped.
	paused  bool          // Pause was called and Resume or Drop has not followed.
	wake    chan struct{} // Closed and replaced when pause state or generation changes.
	written int64         // Frames enqueued since open or the last Drop.
	base    int64         // Frames played in native timelines that ended with a drain.
	segment int64         // Frames enqueued since the native queue last started.
	last    int64         // Last frame position returned.
	latency float64       // Output device latency in queue frames; 0 if unknown.
}

// ErrDropped reports that Drop discarded the frames of a write or drain that was in progress.
var ErrDropped = errors.New("coreaudio: playback was dropped")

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
		writer: make(chan struct{}, 1),
		wake:   make(chan struct{}),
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

	// The latency is read once. When it cannot be read, Position does not
	// subtract it and reports frames handed to the device instead of heard.
	p.latency = p.outputLatencyFrames(uid)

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
	p.queued.Add(-1)
	select {
	case p.free <- buffer:
	default:
	}
}

// PCMFormat reports the input format accepted by the AudioQueue.
func (p *Playback[T]) PCMFormat() audio.Format { return p.format.Clone() }

// PreferredBlockFrames reports the capacity of one native queue buffer.
func (p *Playback[T]) PreferredBlockFrames() int { return p.block }

// BufferFrames reports the frames all queue buffers hold, and one buffer's
// capacity as the period.
func (p *Playback[T]) BufferFrames() (buffer, period int) { return p.block * cap(p.free), p.block }

// WriteFrames copies PCM to the native queue, waiting for space when needed.
// While the playback is paused it blocks before enqueuing anything, until
// [Playback.Resume], [Playback.Drop], Close or cancellation of the playback
// context. Drop makes a write in progress return the frames written so far and
// [ErrDropped]. A write that starts after Drop returns is unaffected.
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

	if err := p.lockWriter(); err != nil {
		return 0, err
	}
	defer p.unlockWriter()

	gen := p.gen.Load()
	for written := 0; ; {
		n, err := p.writeBlock(gen, src, written, min(p.block, frames-written))
		written += n
		if err != nil || written == frames {
			return written, err
		}
	}
}

// writeBlock enqueues one block. It holds the gate only to inspect or change
// state and to call the native queue, never while it waits.
func (p *Playback[T]) writeBlock(gen uint64, src audio.Buffer[T], offset, frames int) (int, error) {
	for {
		if err := p.lock(); err != nil {
			return 0, err
		}
		if p.gen.Load() != gen {
			p.unlock()
			return 0, ErrDropped
		}
		paused, wake := p.paused, p.wake
		p.unlock()

		var buffer *audioQueueBuffer
		if paused {
			select {
			case <-p.ctx.Done():
				return 0, context.Cause(p.ctx)
			case <-wake:
			}
			continue
		}
		select {
		case <-p.ctx.Done():
			return 0, context.Cause(p.ctx)
		case <-wake:
			continue // Pause, resume or drop while waiting for a buffer.
		case buffer = <-p.free:
		}

		if err := p.lock(); err != nil {
			return 0, err
		}
		if p.gen.Load() != gen {
			p.recycle(buffer)
			p.unlock()
			return 0, ErrDropped
		}
		if p.paused {
			p.recycle(buffer)
			p.unlock()
			continue
		}
		n, err := p.enqueue(buffer, src, offset, frames)
		p.unlock()
		return n, err
	}
}

// recycle puts back a buffer that was never enqueued.
func (p *Playback[T]) recycle(buffer *audioQueueBuffer) {
	select {
	case p.free <- buffer:
	default:
	}
}

// enqueue fills and enqueues buffer, and starts the queue when it is stopped.
// The caller holds the gate.
func (p *Playback[T]) enqueue(buffer *audioQueueBuffer, src audio.Buffer[T], offset, frames int) (int, error) {
	samples := unsafe.Slice((*T)(buffer.data), frames*len(src))
	for channel, plane := range src {
		for frame, sample := range plane[offset : offset+frames] {
			samples[frame*len(src)+channel] = sample
		}
	}
	buffer.size = uint32(len(samples)) * uint32(unsafe.Sizeof(*new(T)))
	p.queued.Add(1)
	if err := statusError("AudioQueueEnqueueBuffer", p.api.enqueue(p.queue, buffer, 0, 0)); err != nil {
		p.queued.Add(-1)
		p.cancel(err)
		return 0, err
	}
	p.written += int64(frames)
	p.segment += int64(frames)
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
// resume afterward. Canceling the playback context interrupts this wait. While
// the playback is paused Drain blocks before it stops the queue, and a pause
// during the wait extends it. [Playback.Drop] makes Drain return [ErrDropped].
func (p *Playback[T]) Drain() error {
	if err := p.lockWriter(); err != nil {
		return err
	}
	defer p.unlockWriter()

	gen := p.gen.Load()
	for {
		if err := p.lock(); err != nil {
			return err
		}
		if p.gen.Load() != gen {
			p.unlock()
			return ErrDropped
		}
		if !p.started {
			p.unlock()
			if p.isPaused() {
				// Nothing is queued. Wait out the pause so Drain
				// returns once playback may continue.
				if err := p.waitUnpaused(gen); err != nil {
					return err
				}
				continue
			}
			return nil
		}
		if p.paused {
			wake := p.wake
			p.unlock()
			select {
			case <-p.ctx.Done():
				return context.Cause(p.ctx)
			case <-wake:
			}
			continue
		}
		err := statusError("AudioQueueStop", p.api.stop(p.queue, 0))
		if err != nil {
			p.cancel(err)
		}
		p.unlock()
		if err != nil {
			return err
		}
		break
	}

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		if err := p.lock(); err != nil {
			return err
		}
		if p.gen.Load() != gen {
			p.unlock()
			return ErrDropped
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
				p.unlock()
				return err
			}
			if running == 0 {
				// The queue timeline restarts at the next start.
				p.started = false
				p.base += p.segment
				p.segment = 0
				p.unlock()
				return nil
			}
		}
		p.unlock()
		select {
		case <-p.ctx.Done():
			return context.Cause(p.ctx)
		case <-ticker.C:
		}
	}
}

func (p *Playback[T]) isPaused() bool {
	if err := p.lock(); err != nil {
		return false
	}
	defer p.unlock()
	return p.paused
}

// waitUnpaused blocks until the pause ends, which Drop does too.
func (p *Playback[T]) waitUnpaused(gen uint64) error {
	for {
		if err := p.lock(); err != nil {
			return err
		}
		if p.gen.Load() != gen {
			p.unlock()
			return ErrDropped
		}
		paused, wake := p.paused, p.wake
		p.unlock()
		if !paused {
			return nil
		}
		select {
		case <-p.ctx.Done():
			return context.Cause(p.ctx)
		case <-wake:
		}
	}
}

// signal wakes every goroutine waiting for a change of pause state or
// generation. The caller holds the gate.
func (p *Playback[T]) signal() {
	close(p.wake)
	p.wake = make(chan struct{})
}

// Pause stops output at once. Queued buffers are kept and play after
// [Playback.Resume]. While paused, WriteFrames and Drain block before they
// enqueue anything. Pause is idempotent and is allowed before the first write,
// where it only marks the playback paused and leaves the queue stopped. It can
// be called from any goroutine, also while a write or drain is blocked.
func (p *Playback[T]) Pause() error {
	if err := p.lock(); err != nil {
		return err
	}
	defer p.unlock()

	if p.paused {
		return nil
	}
	if p.started {
		if err := statusError("AudioQueuePause", p.api.pause(p.queue)); err != nil {
			return err
		}
	}
	p.paused = true
	p.signal()
	return nil
}

// Resume restarts output after [Playback.Pause]; queued buffers play from
// where they stopped and blocked writes continue. Resume is idempotent. When
// nothing was ever started it only clears the paused flag.
func (p *Playback[T]) Resume() error {
	if err := p.lock(); err != nil {
		return err
	}
	defer p.unlock()

	if !p.paused {
		return nil
	}
	if p.started {
		// AudioQueueStart resumes a paused queue.
		if err := statusError("AudioQueueStart", p.api.start(p.queue, 0)); err != nil {
			return err
		}
	}
	p.paused = false
	p.signal()
	return nil
}

// dropWait bounds the wait for the native queue to return its buffers.
const dropWait = 2 * time.Second

// Drop discards every queued buffer at once and ends a pause. The queue and
// its format are kept, and the next write starts playback right away. A write
// or drain in progress, including one blocked by a pause or by a full queue,
// returns [ErrDropped] with the frames it wrote before. A write that starts
// after Drop returns is unaffected. Position restarts from zero.
//
// Drop stops the AudioQueue immediately rather than resetting it. Observed
// on macOS with a running 44.1 kHz queue: AudioQueueReset returned all
// buffers in about 3 ms and left the queue running, but its sample time kept
// advancing through the silence, so a later Position could not tell silence
// from audio. AudioQueueStop with immediate set returned the buffers in about
// 12 ms, and the sample time restarted at the next AudioQueueStart, which
// costs the next write about 20 ms to become audible.
func (p *Playback[T]) Drop() error {
	if err := p.lock(); err != nil {
		return err
	}
	defer p.unlock()

	p.gen.Add(1)
	p.paused = false
	p.signal()
	if p.started {
		if err := statusError("AudioQueueStop", p.api.stop(p.queue, 1)); err != nil {
			p.cancel(err)
			return err
		}
		p.started = false
	}
	p.written, p.base, p.segment, p.last = 0, 0, 0, 0

	// The gate stays held so no write enqueues before every buffer is back.
	// The output callback runs on the run loop goroutine and needs no gate.
	deadline := time.NewTimer(dropWait)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for p.queued.Load() > 0 {
		select {
		case <-p.ctx.Done():
			return context.Cause(p.ctx)
		case <-deadline.C:
			return errors.New("CoreAudio did not return the dropped buffers")
		case <-tick.C:
		}
	}
	return nil
}

// Position reports the frames heard since open or the last [Playback.Drop],
// and the delay until a frame written now is heard. The frame count never
// decreases between drops and stays fixed while paused. It is the queue's
// current sample time plus the frames of earlier drained timelines, minus the
// output device latency, limited to the frames written. Position can be
// called from any goroutine, also while a write or drain is blocked.
func (p *Playback[T]) Position() (frames int64, delay time.Duration, err error) {
	if err := p.lock(); err != nil {
		return 0, 0, err
	}
	defer p.unlock()

	heard := p.base
	if p.started {
		var stamp audioTimeStamp
		var discontinuity uint8
		status := p.api.currentTime(p.queue, 0, &stamp, &discontinuity)
		switch {
		case status == 0 && stamp.flags&sampleTimeValid != 0:
			heard = p.base + int64(math.Floor(stamp.sampleTime-p.latency))
		default:
			// The timeline is unavailable, for example before the first
			// buffer plays. Keep the last position.
			heard = p.last
		}
	}
	heard = min(heard, p.written)
	heard = max(heard, 0, p.last)
	p.last = heard
	pending := p.written - heard
	return heard, time.Duration(float64(pending) / float64(p.format.RateHz) * float64(time.Second)), nil
}

// Close aborts playback and releases its native resources. It is safe to call
// Close concurrently with a blocked write or drain.
func (p *Playback[T]) Close() error {
	p.cancel(os.ErrClosed)
	<-p.done
	return p.closeErr
}

func (p *Playback[T]) lockWriter() error {
	select {
	case <-p.ctx.Done():
		return context.Cause(p.ctx)
	case p.writer <- struct{}{}:
	}
	if err := context.Cause(p.ctx); err != nil {
		p.unlockWriter()
		return err
	}
	return nil
}

func (p *Playback[T]) unlockWriter() { <-p.writer }

// lock takes the gate unless the playback context is done. No native call may
// run after the run goroutine took the gate to dispose the queue.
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
