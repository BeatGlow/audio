// Package alsa lists and opens ALSA playback devices and raw MIDI input ports.
//
// Use [List] and [Card.Devices] for discovery, and close each card when done.
// [OpenPlayback] opens an int16, int32 or float32 sink on Linux AMD64 and ARM64.
// Read the negotiated format with [Playback.PCMFormat]. Call [Playback.Drain] to
// play queued frames before releasing the device with [Playback.Close].
//
// [MIDIInputs] lists raw MIDI input ports on Linux and [OpenMIDIInput] opens one
// by its ALSA name, such as hw:1,0,0, as an [io.Reader] of MIDI bytes. Wrap it in
// [github.com/BeatGlow/audio/synth/midi.NewArrivalReader] and feed the result to
// [github.com/BeatGlow/audio/synth.Live]. Both use the device nodes directly,
// without cgo or libasound.
package alsa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// PlaybackSample describes the native PCM sample types supported by ALSA playback.
type PlaybackSample interface {
	~int16 | ~int32 | ~float32
}

const maxPlaybackChannels = 10

// PlaybackConfig contains the requested ALSA PCM parameters.
type PlaybackConfig struct {
	Device       string // ALSA PCM name. An empty name selects "default".
	RateHz       int    // Requested sample rate. ALSA may select a nearby rate.
	Channels     int    // Required channel count, from 1 to 10.
	PeriodFrames int    // Requested period. Zero requests approximately 10 ms.

	// Bits is the sample width. Zero selects the sample type's natural width:
	// 16 for int16, 32 for int32 and float32. An int32 sink also accepts 24,
	// which uses S24_LE with 24-bit values right-justified in each int32.
	// Other combinations are rejected.
	Bits int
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

	// chmap reports that the layout came from the PCM's channel map.
	chmap bool
	// clamp24 limits int32 samples to the signed 24-bit range.
	clamp24 bool
}

var (
	_ audio.Sink[int16]   = (*Playback[int16])(nil)
	_ audio.Sink[int32]   = (*Playback[int32])(nil)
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

	encoding, err := playbackEncoding[T](config.Bits)
	if err != nil {
		return nil, err
	}
	pcm, format, period, chmap, err := openPlaybackPCM(ctx, config, encoding)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, pcm.close())
	}
	p := newPlayback[T](ctx, pcm, format, period)
	p.chmap = chmap
	return p, nil
}

// playbackEncoding returns the encoding for sample type T at the requested width.
func playbackEncoding[T PlaybackSample](bits int) (audio.Encoding, error) {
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
		return audio.Encoding{}, fmt.Errorf("alsa: unsupported playback width of %d bits for %s samples", bits, reflect.TypeFor[T]())
	}
	natural.Bits = bits
	return natural, nil
}

// playbackSampleFormat maps a playback encoding to the ALSA hardware format.
func playbackSampleFormat(encoding audio.Encoding) sampleFormat {
	switch {
	case encoding.Kind == audio.FloatPCM:
		return formatFloat32
	case encoding.Bits == 24:
		return formatInt24 // S24_LE
	case encoding.Bits == 32:
		return formatInt32
	default:
		return formatInt16
	}
}

// layoutFromPositions converts snd_pcm_chmap_t position values to a layout.
func layoutFromPositions(positions []uint32) (audio.Layout, error) {
	table := [...]audio.Channel{
		2:  audio.Mono,
		3:  audio.FrontLeft,
		4:  audio.FrontRight,
		5:  audio.BackLeft,
		6:  audio.BackRight,
		7:  audio.FrontCenter,
		8:  audio.Subwoofer,
		9:  audio.SideLeft,
		10: audio.SideRight,
		11: audio.BackCenter,
	}
	layout := make(audio.Layout, len(positions))
	for i, position := range positions {
		// The driver-specific flag means the low bits are not a standard position.
		if position&(1<<17) != 0 {
			return nil, fmt.Errorf("driver-specific channel position %#x", position)
		}
		index := position & 0xffff // SND_CHMAP_POSITION_MASK
		if index < 2 || index >= uint32(len(table)) || slices.Contains(layout[:i], table[index]) {
			return nil, fmt.Errorf("unsupported or repeated channel position %#x", position)
		}
		layout[i] = table[index]
	}
	return layout, nil
}

// DeviceLayout returns the channel layout of the named PCM, with the most
// channels the device reports in its channel map. A PCM without a channel map,
// or a sound server plugin such as pipewire or pulse, yields stereo, or mono
// for a one-channel device. An empty name selects
// "default". The PCM is closed before DeviceLayout returns.
func DeviceLayout(ctx context.Context, name string) (audio.Layout, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.ContainsRune(name, 0) {
		return nil, errors.New("alsa: PCM name contains NUL")
	}
	if name == "" {
		name = "default"
	}
	return deviceLayout(ctx, name)
}

// HasChannelMap reports whether the PCM reported a channel map, so that
// PCMFormat names the device's channel positions. Without one, only mono and
// stereo are opened and the order is assumed. It is false for sound server
// plugins such as pipewire and pulse, which accept any map and mix to their
// sink themselves.
func (p *Playback[T]) HasChannelMap() bool {
	return p.chmap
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

		clamp24: format.Encoding.Kind == audio.SignedPCM && format.Encoding.Bits == 24,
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
		if p.clamp24 {
			for i, v := range p.packed[:chunk*channels] {
				p.packed[i] = T(max(-1<<23, min(1<<23-1, int32(v))))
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
// If frames were written since the last Drain, it first adds 20 ms of silence,
// or one period if that is longer. Some devices stop a few milliseconds early,
// and the silence keeps that from cutting off the end of the audio.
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
