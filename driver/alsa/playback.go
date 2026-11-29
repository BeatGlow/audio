// Package alsa discovers ALSA PCM endpoints and opens Linux playback streams.
//
// Use [List] and [Card.Devices] for discovery, and close each card when done.
// [OpenPlayback] opens an int16 or float32 sink on Linux AMD64 and ARM64.
// Read the negotiated format with [Playback.PCMFormat]. Call [Playback.Drain]
// to play queued frames before releasing the device with [Playback.Close].
package alsa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// ErrPlaybackUnsupported indicates that ALSA playback is unavailable on this platform.
var ErrPlaybackUnsupported = errors.New("alsa: playback requires Linux AMD64 or ARM64")

// PlaybackSample describes the native PCM sample types supported by ALSA playback.
type PlaybackSample interface {
	~int16 | ~float32
}

const maxPlaybackChannels = 10

// PlaybackConfig contains the requested ALSA PCM parameters.
type PlaybackConfig struct {
	Device       string // ALSA PCM name. An empty name selects "default".
	RateHz       int    // Requested sample rate. ALSA may select a nearby rate.
	Channels     int    // Required channel count, from 1 to 10.
	PeriodFrames int    // Requested period. Zero requests approximately 10 ms.
}

type playbackPCM interface {
	writeFrames(context.Context, unsafe.Pointer, int) (int, error)
	drain(context.Context) error
	close() error
}

// Playback is a planar sink whose channels follow the device's negotiated order.
// A Playback must be closed when it is no longer needed.
type Playback[T PlaybackSample] struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	pcm    playbackPCM
	format audio.Format
	period int
	packed []T
}

var (
	_ audio.Sink[int16]   = (*Playback[int16])(nil)
	_ audio.Sink[float32] = (*Playback[float32])(nil)
	_ audio.BlockSizeHint = (*Playback[int16])(nil)
)

// OpenPlayback opens a nonblocking ALSA playback PCM. The context governs both
// opening and subsequent writes and drains. The sample type fixes the native
// encoding. PCMFormat reports the negotiated rate and channel order.
// A nil context returns [audio.ErrNilContext].
func OpenPlayback[T PlaybackSample](ctx context.Context, config PlaybackConfig) (*Playback[T], error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if config.RateHz < 1 || uint64(config.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("alsa: invalid playback rate %d", config.RateHz)
	}
	if config.Channels < 1 || config.Channels > maxPlaybackChannels {
		return nil, fmt.Errorf("alsa: invalid playback channel count %d", config.Channels)
	}
	if config.PeriodFrames < 0 {
		return nil, fmt.Errorf("alsa: invalid playback period %d", config.PeriodFrames)
	}
	if strings.ContainsRune(config.Device, 0) {
		return nil, errors.New("alsa: PCM name contains NUL")
	}
	if config.Device == "" {
		config.Device = "default"
	}
	if config.PeriodFrames == 0 {
		config.PeriodFrames = max(1, config.RateHz/100)
	}

	encoding := audio.Encoding{
		Kind: audio.SignedPCM,
		Bits: 16,
	}
	if reflect.TypeFor[T]().Kind() == reflect.Float32 {
		encoding = audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		}
	}
	pcm, format, period, err := openPlaybackPCM(ctx, config, encoding)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, pcm.close())
	}
	return newPlayback[T](ctx, pcm, format, period), nil
}

func newPlayback[T PlaybackSample](ctx context.Context, pcm playbackPCM, format audio.Format, period int) *Playback[T] {
	ctx, cancel := context.WithCancel(ctx)
	return &Playback[T]{
		ctx:    ctx,
		cancel: cancel,
		pcm:    pcm,
		format: format,
		period: period,
		packed: make([]T, min(period, 4096)*len(format.Layout)),
	}
}

// PCMFormat returns the rate, channel order, and encoding selected for playback.
func (p *Playback[T]) PCMFormat() audio.Format {
	return p.format.Clone()
}

// PreferredBlockFrames returns the negotiated ALSA period in frames.
func (p *Playback[T]) PreferredBlockFrames() int {
	return p.period
}

// WriteFrames writes complete frames from equal-length channel slices. On
// cancellation or device failure it returns the number accepted before the error.
func (p *Playback[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pcm == nil {
		return 0, os.ErrClosed
	}
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	channels := len(p.format.Layout)
	if len(src) != channels {
		return 0, fmt.Errorf("alsa: playback needs %d channels, got %d", channels, len(src))
	}
	frames := len(src[0])
	for _, channel := range src[1:] {
		if len(channel) != frames {
			return 0, errors.New("alsa: playback channel lengths differ")
		}
	}
	if frames == 0 {
		return 0, nil
	}

	var pin runtime.Pinner
	pin.Pin(&p.packed[0])
	defer pin.Unpin()

	written := 0
	for written < frames {
		if err := p.ctx.Err(); err != nil {
			return written, err
		}
		chunk := min(frames-written, len(p.packed)/channels)
		for i := range chunk {
			for c, channel := range src {
				p.packed[i*channels+c] = channel[written+i]
			}
		}
		for offset := 0; offset < chunk; {
			remaining := chunk - offset
			n, err := p.pcm.writeFrames(p.ctx, unsafe.Pointer(&p.packed[offset*channels]), remaining)
			if n < 0 || n > remaining || n == 0 && err == nil {
				return written, fmt.Errorf("alsa: playback made invalid write progress %d of %d frames", n, remaining)
			}
			offset += n
			written += n
			if err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

// Drain waits for pending frames to play. The PCM can accept new frames afterward.
func (p *Playback[T]) Drain() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pcm == nil {
		return os.ErrClosed
	}
	return p.pcm.drain(p.ctx)
}

// Close cancels pending operations and releases the PCM. Use Drain first to wait
// for queued frames to play. Close is safe to call more than once.
func (p *Playback[T]) Close() error {
	p.cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pcm == nil {
		return nil
	}
	err := p.pcm.close()
	p.pcm = nil
	p.packed = nil
	return err
}
