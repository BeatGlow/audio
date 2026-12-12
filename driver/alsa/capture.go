package alsa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// CaptureSample describes the native PCM sample types supported by ALSA capture.
type CaptureSample interface {
	~int16 | ~int32 | ~float32
}

// CaptureDevice is an ALSA PCM name and its optional display description.
type CaptureDevice struct {
	Name        string // Pass as [CaptureConfig.Device].
	Description string
}

// CaptureConfig contains the requested ALSA capture PCM parameters.
type CaptureConfig struct {
	Device   string // ALSA PCM name. An empty name selects "default".
	RateHz   int    // Requested sample rate. Zero requests 48000. ALSA may select a nearby rate.
	Channels int    // Channel count, from 1 to 10. Zero selects stereo, or mono for a one-channel device.

	// Bits is the sample width. Zero selects the sample type's natural width:
	// 16 for int16, 32 for int32 and float32. An int32 source also accepts 24,
	// which uses S24_LE with 24-bit values right-justified in each int32.
	Bits int
}

const defaultCaptureRate = 48000

// capturePCM is the device behind a [Capture]. readFrames returns at least one
// frame or an error. It returns io.EOF after close, and context.Cause(ctx)
// once ctx ends. Calls are serialized by the caller, except close, which wakes
// a blocked readFrames and waits for it to return.
type capturePCM interface {
	readFrames(ctx context.Context, frames unsafe.Pointer, count int) (int, error)
	dropped() int64
	close() error
}

// Capture is a planar source of recorded frames whose channels follow the
// device's negotiated order. A Capture must be closed when it is no longer
// needed.
//
// The device records continuously. When the reader falls behind by more than
// the device buffer, Capture discards the backlog and continues with the
// newest audio. [Capture.Dropped] counts the discarded frames. A read never
// returns an overrun error.
type Capture[T CaptureSample] struct {
	// mu serializes readers and guards packed. Close never takes it, so it
	// works while a read is blocked.
	mu     sync.Mutex
	pcm    capturePCM // never nil
	format audio.Format
	packed []T

	// sign24 extends 24-bit samples that the device may leave with
	// undefined upper bits.
	sign24 bool
}

var (
	_ audio.ContextSource[int16]   = (*Capture[int16])(nil)
	_ audio.ContextSource[int32]   = (*Capture[int32])(nil)
	_ audio.ContextSource[float32] = (*Capture[float32])(nil)
)

// OpenCapture opens a nonblocking ALSA capture PCM and starts recording. The
// context bounds only the open. The sample type fixes the native encoding.
// PCMFormat reports the negotiated rate and channel order. A nil context
// returns [audio.ErrNilContext].
func OpenCapture[T CaptureSample](ctx context.Context, config CaptureConfig) (*Capture[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if config.RateHz == 0 {
		config.RateHz = defaultCaptureRate
	}
	if config.RateHz < 1 || uint64(config.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("alsa: invalid capture rate %d", config.RateHz)
	}
	if config.Channels < 0 || config.Channels > maxPlaybackChannels {
		return nil, fmt.Errorf("alsa: invalid capture channel count %d", config.Channels)
	}
	if strings.ContainsRune(config.Device, 0) {
		return nil, errors.New("alsa: PCM name contains NUL")
	}
	if config.Device == "" {
		config.Device = "default"
	}
	encoding, err := captureEncoding[T](config.Bits)
	if err != nil {
		return nil, err
	}
	pcm, format, err := openCapturePCM(ctx, config, encoding)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, pcm.close())
	}
	return &Capture[T]{
		pcm:    pcm,
		format: format,
		packed: make([]T, 4096*len(format.Layout)),
		sign24: encoding.Kind == audio.SignedPCM && encoding.Bits == 24,
	}, nil
}

// captureEncoding returns the encoding for sample type T at the requested width.
func captureEncoding[T CaptureSample](bits int) (audio.Encoding, error) {
	var natural audio.Encoding
	var allowed []int
	switch reflect.TypeFor[T]().Kind() {
	case reflect.Float32:
		natural, allowed = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, []int{32}
	case reflect.Int32:
		natural, allowed = audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, []int{24, 32}
	default:
		natural, allowed = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}, []int{16}
	}
	if bits == 0 {
		return natural, nil
	}
	if !slices.Contains(allowed, bits) {
		return audio.Encoding{}, fmt.Errorf("alsa: unsupported capture width of %d bits for %s samples", bits, reflect.TypeFor[T]())
	}
	natural.Bits = bits
	return natural, nil
}

// PCMFormat returns the rate, channel order and encoding the device opened.
func (c *Capture[T]) PCMFormat() audio.Format {
	return c.format.Clone()
}

// ReadFrames reads recorded frames into dst. It blocks until at least one
// frame is available and returns what the device has, up to the length of dst.
// After [Capture.Close] it returns io.EOF.
func (c *Capture[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return c.ReadFramesContext(context.Background(), dst)
}

// ReadFramesContext is ReadFrames that also returns when ctx ends, with
// context.Cause(ctx). The wait is sliced, so the return follows the
// cancellation within a few tens of milliseconds. Reads must not run
// concurrently with each other.
func (c *Capture[T]) ReadFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, audio.ErrNilContext
	}
	channels := len(c.format.Layout)
	if len(dst) != channels {
		return 0, fmt.Errorf("alsa: capture has %d channels, got %d", channels, len(dst))
	}
	frames := len(dst[0])
	for _, channel := range dst[1:] {
		frames = min(frames, len(channel))
	}
	if frames == 0 {
		return 0, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	var pin runtime.Pinner
	pin.Pin(&c.packed[0])
	defer pin.Unpin()

	chunk := min(frames, len(c.packed)/channels)
	n, err := c.pcm.readFrames(ctx, unsafe.Pointer(&c.packed[0]), chunk)
	if n < 0 || n > chunk || n == 0 && err == nil {
		return 0, fmt.Errorf("alsa: capture made invalid read progress %d of %d frames", n, chunk)
	}
	for i := range n {
		for ch, plane := range dst {
			v := c.packed[i*channels+ch]
			if c.sign24 {
				v = T(int32(v) << 8 >> 8)
			}
			plane[i] = v
		}
	}
	return n, err
}

// Dropped reports the frames discarded so far because the reader fell behind
// the device buffer. After an overrun whose loss the device does not report,
// it counts the whole buffer. It is safe to call from any goroutine.
func (c *Capture[T]) Dropped() int64 {
	return c.pcm.dropped()
}

// Close stops recording and releases the PCM. A blocked read returns
// io.EOF. Close waits for that read to leave the device, which takes at most
// one wait slice. It is safe to call more than once and from any goroutine.
func (c *Capture[T]) Close() error {
	return c.pcm.close()
}
