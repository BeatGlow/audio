//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"

	"github.com/ebitengine/purego"
)

const (
	pcmNonblock = 1 // SND_PCM_NONBLOCK

	playbackWait = 20 * time.Millisecond
)

type playbackAPI struct {
	open      func(*uintptr, string, int32, int32) int32
	close     func(uintptr) int32
	writei    func(uintptr, unsafe.Pointer, uint) int
	wait      func(uintptr, int32) int32
	prepare   func(uintptr) int32
	resume    func(uintptr) int32
	drain     func(uintptr) int32
	state     func(uintptr) int32
	silence   func(int32, unsafe.Pointer, uint) int32
	toBytes   func(uintptr, int) int
	getParams func(uintptr, *uint, *uint) int32
	getChmap  func(uintptr) *uint32
	free      func(unsafe.Pointer)
	pause     func(uintptr, int32) int32
	drop      func(uintptr) int32
	delay     func(uintptr, *int64) int32 // snd_pcm_sframes_t is long, 64 bits here

	nameHint     func(int32, string, **unsafe.Pointer) int32
	getNameHint  func(unsafe.Pointer, string) *byte
	freeNameHint func(*unsafe.Pointer) int32

	hwAlloc         func(*uintptr) int32
	hwFree          func(uintptr)
	hwAny           func(uintptr, uintptr) int32
	hwSetResample   func(uintptr, uintptr, uint32) int32
	hwSetAccess     func(uintptr, uintptr, int32) int32
	hwSetFormat     func(uintptr, uintptr, int32) int32
	hwSetChannels   func(uintptr, uintptr, uint32) int32
	hwSetRateNear   func(uintptr, uintptr, *uint32, *int32) int32
	hwSetPeriodNear func(uintptr, uintptr, *uint, *int32) int32
	hwSetBufferNear func(uintptr, uintptr, *uint) int32
	hwApply         func(uintptr, uintptr) int32
	hwGetRate       func(uintptr, *uint32, *int32) int32
	hwCanPause      func(uintptr) int32
	swAlloc         func(*uintptr) int32
	swFree          func(uintptr)
	swCurrent       func(uintptr, uintptr) int32
	swSetStart      func(uintptr, uintptr, uint) int32
	swSetAvailMin   func(uintptr, uintptr, uint) int32
	swApply         func(uintptr, uintptr) int32

	hwGetChannelsMax func(uintptr, *uint32) int32

	// Capture.
	readi       func(uintptr, unsafe.Pointer, uint) int
	availUpdate func(uintptr) int
	start       func(uintptr) int32

	// Optional: absent from libasound older than 1.0.27.
	queryChmaps func(uintptr) *unsafe.Pointer
	freeChmaps  func(*unsafe.Pointer)
	pcmType     func(uintptr) int32
	forward     func(uintptr, uint) int // snd_pcm_forward, used by capture
}

// Keep the library loaded for as long as these function pointers are reachable.
var loadPlaybackAPI = sync.OnceValues(func() (*playbackAPI, error) {
	library, err := purego.Dlopen("libasound.so.2", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("load ALSA playback library: %w", err)
	}
	api := &playbackAPI{}
	for _, fn := range []struct {
		name string
		ptr  any
	}{
		{
			"snd_pcm_open",
			&api.open,
		},
		{
			"snd_pcm_close",
			&api.close,
		},
		{
			"snd_pcm_writei",
			&api.writei,
		},
		{
			"snd_pcm_wait",
			&api.wait,
		},
		{
			"snd_pcm_prepare",
			&api.prepare,
		},
		{
			"snd_pcm_resume",
			&api.resume,
		},
		{
			"snd_pcm_drain",
			&api.drain,
		},
		{
			"snd_pcm_pause",
			&api.pause,
		},
		{
			"snd_pcm_drop",
			&api.drop,
		},
		{
			"snd_pcm_delay",
			&api.delay,
		},
		{
			"snd_pcm_hw_params_can_pause",
			&api.hwCanPause,
		},
		{
			"snd_pcm_state",
			&api.state,
		},
		{
			"snd_pcm_format_set_silence",
			&api.silence,
		},
		{
			"snd_pcm_frames_to_bytes",
			&api.toBytes,
		},
		{
			"snd_pcm_get_params",
			&api.getParams,
		},
		{
			"snd_pcm_get_chmap",
			&api.getChmap,
		},
		{
			"free",
			&api.free,
		},
		{
			"snd_device_name_hint",
			&api.nameHint,
		},
		{
			"snd_device_name_get_hint",
			&api.getNameHint,
		},
		{
			"snd_device_name_free_hint",
			&api.freeNameHint,
		},
		{
			"snd_pcm_hw_params_malloc",
			&api.hwAlloc,
		},
		{
			"snd_pcm_hw_params_free",
			&api.hwFree,
		},
		{
			"snd_pcm_hw_params_any",
			&api.hwAny,
		},
		{
			"snd_pcm_hw_params_set_rate_resample",
			&api.hwSetResample,
		},
		{
			"snd_pcm_hw_params_set_access",
			&api.hwSetAccess,
		},
		{
			"snd_pcm_hw_params_set_format",
			&api.hwSetFormat,
		},
		{
			"snd_pcm_hw_params_set_channels",
			&api.hwSetChannels,
		},
		{
			"snd_pcm_hw_params_set_rate_near",
			&api.hwSetRateNear,
		},
		{
			"snd_pcm_hw_params_set_period_size_near",
			&api.hwSetPeriodNear,
		},
		{
			"snd_pcm_hw_params_set_buffer_size_near",
			&api.hwSetBufferNear,
		},
		{
			"snd_pcm_hw_params",
			&api.hwApply,
		},
		{
			"snd_pcm_hw_params_get_rate",
			&api.hwGetRate,
		},
		{
			"snd_pcm_hw_params_get_channels_max",
			&api.hwGetChannelsMax,
		},
		{
			"snd_pcm_readi",
			&api.readi,
		},
		{
			"snd_pcm_avail_update",
			&api.availUpdate,
		},
		{
			"snd_pcm_start",
			&api.start,
		},
		{
			"snd_pcm_sw_params_malloc",
			&api.swAlloc,
		},
		{
			"snd_pcm_sw_params_free",
			&api.swFree,
		},
		{
			"snd_pcm_sw_params_current",
			&api.swCurrent,
		},
		{
			"snd_pcm_sw_params_set_start_threshold",
			&api.swSetStart,
		},
		{
			"snd_pcm_sw_params_set_avail_min",
			&api.swSetAvailMin,
		},
		{
			"snd_pcm_sw_params",
			&api.swApply,
		},
	} {
		address, err := purego.Dlsym(library, fn.name)
		if err != nil {
			_ = purego.Dlclose(library)
			return nil, fmt.Errorf("load ALSA playback function %s: %w", fn.name, err)
		}
		purego.RegisterFunc(fn.ptr, address)
	}
	for _, fn := range []struct {
		name string
		ptr  any
	}{
		{"snd_pcm_query_chmaps", &api.queryChmaps},
		{"snd_pcm_free_chmaps", &api.freeChmaps},
		{"snd_pcm_type", &api.pcmType},
		{"snd_pcm_forward", &api.forward},
	} {
		if address, err := purego.Dlsym(library, fn.name); err == nil {
			purego.RegisterFunc(fn.ptr, address)
		}
	}
	return api, nil
})

type alsaPlaybackPCM struct {
	api    *playbackAPI
	handle uintptr

	// sample, channels and tail describe the silence written before a drain.
	sample   sampleFormat
	channels int
	tail     int

	// Set by configure and read-only afterward.
	rate         int
	bufferFrames int
	frameBytes   int
	canPause     bool // snd_pcm_hw_params_can_pause

	// forceFallback makes Pause drop and replay even when the hardware can
	// pause. Tests set it before use.
	forceFallback bool
	// blocked, when set, is called just before a write or drain waits for a
	// resume. Tests set it before use.
	blocked func()

	// xruns counts recoveries from EPIPE in the write and drain paths.
	xruns atomic.Int64

	// ctl guards the handle's native calls and the fields below. It is never
	// held across snd_pcm_wait, a timer, or a wait for wake.
	ctl sync.Mutex
	// closed reports that the handle is released.
	closed bool
	// written reports that user frames await their drain padding.
	written bool
	// gen counts drops. wake is closed and replaced on every state change.
	gen  uint64
	wake chan struct{}

	paused      bool
	pauseMode   pauseMode
	pausedPos   int64
	pausedDelay time.Duration

	userFrames  int64 // user frames written to the device and not replayed
	tailPending int64 // drain padding frames written since the last drain
	lastPos     int64 // last position returned
	ring        frameRing
	replay      []byte // frames to write back at Resume, fallback only
}

// PCM states from snd_pcm_state_t.
const (
	pcmStatePrepared = 2
	pcmStateRunning  = 3
	pcmStateXRun     = 4
	pcmStateDraining = 5
	pcmStatePaused   = 6
)

func openPlaybackPCM(ctx context.Context, config PlaybackConfig, encoding audio.Encoding) (_ playbackPCM, _ audio.Format, _ int, _ bool, err error) {
	device, rate, period, err := openPlaybackDevice(ctx, config, playbackSampleFormat(encoding))
	if err != nil {
		return nil, audio.Format{}, 0, false, err
	}
	layout, chmap, err := device.channelLayout(config.Channels)
	if err != nil {
		return nil, audio.Format{}, 0, false, errors.Join(fmt.Errorf("read ALSA playback PCM %q channel map: %w", config.Device, err), device.close())
	}
	chmap = chmap && !device.soundServer()
	return device, audio.Format{RateHz: rate, Layout: layout, Encoding: encoding}, period, chmap, nil
}

// pcmTypeIOPlug is SND_PCM_TYPE_IOPLUG, the type of external I/O plugins such
// as pipewire and pulse.
const pcmTypeIOPlug = 28

// soundServer reports whether the PCM is an external I/O plugin. Sound server
// plugins accept any standard channel map and mix to their sink themselves,
// so their maps do not describe the device.
func (p *alsaPlaybackPCM) soundServer() bool {
	return p.api.pcmType != nil && p.api.pcmType(p.handle) == pcmTypeIOPlug
}

// deviceLayout opens the PCM only to read its channel map, then closes it.
func deviceLayout(ctx context.Context, name string) (_ audio.Layout, err error) {
	api, err := loadPlaybackAPI()
	if err != nil {
		return nil, err
	}
	var handle uintptr
	var pin runtime.Pinner
	pin.Pin(&handle)
	defer pin.Unpin()
	if code := api.open(&handle, name, pcmPlayback, pcmNonblock); code < 0 {
		return nil, fmt.Errorf("open ALSA playback PCM %q: %w", name, syscall.Errno(-code))
	}
	device := &alsaPlaybackPCM{api: api, handle: handle}
	defer func() {
		if cerr := device.close(); err == nil {
			err = cerr
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !device.soundServer() {
		if layout := device.queryLayout(); layout != nil {
			return layout, nil
		}
	}

	// No usable channel map: use the widest channel count the PCM accepts.
	var hw uintptr
	var most uint32
	pin.Pin(&hw)
	pin.Pin(&most)
	if code := api.hwAlloc(&hw); code < 0 {
		return nil, playbackErr("allocate hardware parameters", int(code))
	}
	defer api.hwFree(hw)
	if code := api.hwAny(handle, hw); code < 0 {
		return nil, playbackErr("read hardware constraints", int(code))
	}
	if code := api.hwGetChannelsMax(hw, &most); code < 0 {
		return nil, playbackErr("read channel count", int(code))
	}
	if most < 2 {
		return audio.Layout{audio.Mono}, nil
	}
	return audio.Layout{audio.FrontLeft, audio.FrontRight}, nil
}

// queryLayout returns the largest layout among the PCM's channel maps, or nil
// when it offers none that can be represented.
func (p *alsaPlaybackPCM) queryLayout() audio.Layout {
	if p.api.queryChmaps == nil || p.api.freeChmaps == nil {
		return nil
	}
	list := p.api.queryChmaps(p.handle)
	if list == nil {
		return nil
	}
	defer p.api.freeChmaps(list)

	// The result is a NULL-terminated array of snd_pcm_chmap_query_t: a type
	// followed by a snd_pcm_chmap_t, which holds a count and that many positions.
	var best audio.Layout
	for i := 0; ; i++ {
		entry := *(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(list), i*int(unsafe.Sizeof(uintptr(0)))))
		if entry == nil {
			break
		}
		header := unsafe.Slice((*uint32)(entry), 2)
		count := int(header[1])
		if count < 1 || count > maxPlaybackChannels || count <= len(best) {
			continue
		}
		layout, err := layoutFromPositions(unsafe.Slice((*uint32)(entry), 2+count)[2:])
		if err == nil {
			best = layout
		}
	}
	return best
}

func openPlaybackDevice(ctx context.Context, config PlaybackConfig, sample sampleFormat) (_ *alsaPlaybackPCM, _ int, _ int, err error) {
	api, err := loadPlaybackAPI()
	if err != nil {
		return nil, 0, 0, err
	}

	// Keep FFI output variables alive and stationary until configuration returns.
	var handle uintptr
	var pin runtime.Pinner
	pin.Pin(&handle)
	defer pin.Unpin()

	code := api.open(&handle, config.Device, pcmPlayback, pcmNonblock)
	if code < 0 {
		return nil, 0, 0, fmt.Errorf("open ALSA playback PCM %q: %w", config.Device, syscall.Errno(-code))
	}
	device := &alsaPlaybackPCM{
		api:    api,
		handle: handle,
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, device.close())
		}
	}()

	rate, period, err := device.configure(ctx, config, sample)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("configure ALSA playback PCM %q: %w", config.Device, err)
	}
	return device, rate, period, nil
}

func (p *alsaPlaybackPCM) bufferSize() int { return p.bufferFrames }

func (p *alsaPlaybackPCM) configure(ctx context.Context, config PlaybackConfig, sample sampleFormat) (int, int, error) {
	api, handle := p.api, p.handle
	var hw, sw uintptr
	var buffer uint
	var canPause bool
	rate, period := uint32(config.RateHz), uint(0)
	var pin runtime.Pinner
	pin.Pin(&hw)
	pin.Pin(&sw)
	pin.Pin(&rate)
	pin.Pin(&period)
	pin.Pin(&buffer)
	defer pin.Unpin()

	// On the supported 64-bit ABIs snd_pcm_uframes_t is unsigned long.
	if code := api.hwAlloc(&hw); code < 0 {
		return 0, 0, playbackErr("allocate hardware parameters", int(code))
	}
	defer api.hwFree(hw)

	if code := api.swAlloc(&sw); code < 0 {
		return 0, 0, playbackErr("allocate software parameters", int(code))
	}
	defer api.swFree(sw)

	setup := []struct {
		op   string
		call func() int32
	}{
		{
			"read hardware constraints",
			func() int32 { return api.hwAny(handle, hw) },
		},
		{
			"disable rate conversion",
			func() int32 { return api.hwSetResample(handle, hw, 0) },
		},
		{
			"select interleaved access",
			func() int32 { return api.hwSetAccess(handle, hw, int32(RWInterleaved)) },
		},
		{
			"select sample encoding",
			func() int32 { return api.hwSetFormat(handle, hw, int32(sample)) },
		},
		{
			"set channel count",
			func() int32 { return api.hwSetChannels(handle, hw, uint32(config.Channels)) },
		},
		{
			"select sample rate",
			func() int32 { return api.hwSetRateNear(handle, hw, &rate, nil) },
		},
		{
			"select period",
			func() int32 {
				// Size from the rate the device selected, which can differ
				// from the request when the device has a fixed rate.
				period, buffer = playbackSizes(rate, config.PeriodTime, config.BufferTime)
				return api.hwSetPeriodNear(handle, hw, &period, nil)
			},
		},
		{
			"select buffer size",
			func() int32 {
				_, buffer = playbackSizes(rate, config.PeriodTime, config.BufferTime)
				buffer = max(buffer, 2*period)
				return api.hwSetBufferNear(handle, hw, &buffer)
			},
		},
		{
			"apply hardware parameters",
			func() int32 { return api.hwApply(handle, hw) },
		},
		{
			"read pause support",
			func() int32 {
				canPause = api.hwCanPause(hw) == 1
				return 0
			},
		},
		{
			"read sample rate",
			func() int32 { return api.hwGetRate(hw, &rate, nil) },
		},
		{
			"read buffer and period",
			func() int32 { return api.getParams(handle, &buffer, &period) },
		},
		{
			"validate buffer and period",
			func() int32 {
				if rate == 0 || period == 0 || period > math.MaxInt || buffer < period {
					return -int32(syscall.EINVAL)
				}
				return 0
			},
		},
		{
			"read software parameters",
			func() int32 { return api.swCurrent(handle, sw) },
		},
		{
			"set minimum available frames",
			func() int32 { return api.swSetAvailMin(handle, sw, period) },
		},
		{
			"set playback start threshold",
			func() int32 {
				return api.swSetStart(handle, sw, min(buffer, period*2))
			},
		},
		{
			"apply software parameters",
			func() int32 { return api.swApply(handle, sw) },
		},
	}
	for _, step := range setup {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if code := step.call(); code < 0 {
			return 0, 0, playbackErr(step.op, int(code))
		}
	}
	p.sample, p.channels = sample, config.Channels
	p.tail = max(int(period), int(rate)/50)
	p.rate, p.bufferFrames, p.canPause = int(rate), int(buffer), canPause
	if p.frameBytes = api.toBytes(handle, 1); p.frameBytes <= 0 {
		return 0, 0, playbackErr("size a frame", min(p.frameBytes, -int(syscall.EINVAL)))
	}
	p.ring = newFrameRing(p.bufferFrames, p.frameBytes)
	return int(rate), int(period), nil
}

// channelLayout reads the opened PCM's channel map. The second result reports
// whether the layout came from a map rather than the mono and stereo defaults.
func (p *alsaPlaybackPCM) channelLayout(channels int) (audio.Layout, bool, error) {
	return pcmChannelLayout(p.api, p.handle, channels)
}

// pcmChannelLayout reads an opened PCM's channel map, for either direction.
func pcmChannelLayout(api *playbackAPI, handle uintptr, channels int) (audio.Layout, bool, error) {
	mapping := api.getChmap(handle)
	if mapping == nil {
		switch channels {
		case 1:
			return audio.Layout{audio.Mono}, false, nil
		case 2:
			return audio.Layout{audio.FrontLeft, audio.FrontRight}, false, nil
		default:
			return nil, false, fmt.Errorf("PCM provided no channel map for %d channels", channels)
		}
	}
	defer api.free(unsafe.Pointer(mapping))

	// snd_pcm_chmap_t contains a count followed by that many position values.
	if int(*mapping) != channels {
		return nil, false, fmt.Errorf("unsupported channel map of %d positions for %d channels", *mapping, channels)
	}
	layout, err := layoutFromPositions(unsafe.Slice(mapping, channels+1)[1:])
	if err != nil {
		return nil, false, err
	}
	return layout, true, nil
}

func (p *alsaPlaybackPCM) writeFrames(ctx context.Context, gen uint64, frames unsafe.Pointer, count int) (int, error) {
	return p.write(ctx, gen, frames, count, false)
}

// write queues frames. With tail set they are drain padding, not user frames.
// After every wait it takes ctl again and checks the drop generation before it
// acts on a return code, so an EPIPE caused by a Drop is not recovered.
func (p *alsaPlaybackPCM) write(ctx context.Context, gen uint64, frames unsafe.Pointer, count int, tail bool) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := p.enter(gen); err != nil {
			return 0, err
		}
		if p.paused {
			if err := p.waitPaused(ctx); err != nil {
				return 0, err
			}
			continue
		}
		code := p.api.writei(p.handle, frames, uint(count))
		if code > 0 {
			p.noteWritten(frames, code, tail)
			p.ctl.Unlock()
			return code, nil
		}
		op := "write"
		if code == 0 || code == -int(syscall.EAGAIN) {
			op = "wait"
			p.ctl.Unlock()
			code = int(p.api.wait(p.handle, int32(playbackWait/time.Millisecond)))
			if err := p.enter(gen); err != nil {
				return 0, err
			}
			if p.paused {
				p.ctl.Unlock()
				continue
			}
		}
		switch code {
		case -int(syscall.EPIPE):
			p.xruns.Add(1)
			p.tailPending = 0
			prepared := int(p.api.prepare(p.handle))
			p.ctl.Unlock()
			if prepared < 0 {
				return 0, playbackErr("recover from underrun", prepared)
			}
		case -int(syscall.ESTRPIPE):
			p.ctl.Unlock()
			if err := p.recoverSuspend(ctx, gen, true); err != nil {
				return 0, err
			}
		case -int(syscall.EINTR), -int(syscall.EAGAIN):
			p.ctl.Unlock()
		default:
			p.ctl.Unlock()
			if code < 0 {
				return 0, playbackErr(op, code)
			}
		}
	}
}

// noteWritten records frames that writei accepted. ctl is held.
func (p *alsaPlaybackPCM) noteWritten(frames unsafe.Pointer, n int, tail bool) {
	if tail {
		p.tailPending += int64(n)
		if p.tailPending >= int64(p.tail) {
			p.written = false
		}
		return
	}
	p.userFrames += int64(n)
	p.written = true
	if p.frameBytes > 0 && len(p.ring.buf) > 0 {
		p.ring.write(unsafe.Slice((*byte)(frames), n*p.frameBytes))
	}
}

// enter takes ctl. It returns an error, with ctl released, when the PCM is
// closed or a drop has advanced the generation past gen.
func (p *alsaPlaybackPCM) enter(gen uint64) error {
	p.ctl.Lock()
	if p.closed {
		p.ctl.Unlock()
		return os.ErrClosed
	}
	if p.gen != gen {
		p.ctl.Unlock()
		return ErrDropped
	}
	return nil
}

func (p *alsaPlaybackPCM) generation() uint64 {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	return p.gen
}

// wakeLocked returns the channel that the next state change closes.
func (p *alsaPlaybackPCM) wakeLocked() chan struct{} {
	if p.wake == nil {
		p.wake = make(chan struct{})
	}
	return p.wake
}

// wakeAll wakes every waiter. ctl is held.
func (p *alsaPlaybackPCM) wakeAll() {
	if p.wake != nil {
		close(p.wake)
		p.wake = nil
	}
}

// waitPaused releases ctl and waits for a state change or cancellation.
func (p *alsaPlaybackPCM) waitPaused(ctx context.Context) error {
	wake, hook := p.wakeLocked(), p.blocked
	p.ctl.Unlock()
	if hook != nil {
		hook()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-wake:
		return nil
	}
}

// recoverSuspend resumes a suspended PCM. With prepare set, a failed resume
// falls back to prepare. ctl must not be held.
func (p *alsaPlaybackPCM) recoverSuspend(ctx context.Context, gen uint64, prepare bool) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.enter(gen); err != nil {
			return err
		}
		code := p.api.resume(p.handle)
		p.ctl.Unlock()
		switch code {
		case 0:
			return nil
		case -int32(syscall.EINTR):
			continue
		case -int32(syscall.EAGAIN):
			if err := waitPlaybackRetry(ctx); err != nil {
				return err
			}
			continue
		}
		err := playbackErr("resume", int(code))
		if !prepare {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if gerr := p.enter(gen); gerr != nil {
			return gerr
		}
		prepared := int(p.api.prepare(p.handle))
		p.ctl.Unlock()
		if prepared < 0 {
			return errors.Join(err, playbackErr("recover from suspend", prepared))
		}
		return nil
	}
}

// drain plays the written frames, then prepares the PCM for new ones. It
// first writes p.tail frames of silence, because some devices stop before the
// last frames reach the output. snd-aloop drops up to one timer tick, 4 ms at
// HZ=250, from what its capture side receives.
func (p *alsaPlaybackPCM) drain(ctx context.Context, gen uint64) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.enter(gen); err != nil {
			return err
		}
		if p.paused {
			if err := p.waitPaused(ctx); err != nil {
				return err
			}
			continue
		}
		if p.written {
			p.ctl.Unlock()
			if err := p.writeSilence(ctx, gen); err != nil {
				return err
			}
			continue // a pause may have come in; check again before draining
		}
		switch code := p.api.drain(p.handle); code {
		case 0:
			return p.finishDrain()
		case -int32(syscall.EINTR):
			p.ctl.Unlock()
		case -int32(syscall.EAGAIN):
			// A nonblocking hw PCM returns EAGAIN even once draining has
			// finished, so the state tells when it is done.
			if p.api.state(p.handle) != pcmStateDraining {
				return p.finishDrain()
			}
			wake := p.wakeLocked()
			p.ctl.Unlock()
			if err := sleepPlayback(ctx, wake); err != nil {
				return err
			}
		case -int32(syscall.ESTRPIPE):
			p.ctl.Unlock()
			if err := p.recoverSuspend(ctx, gen, false); err != nil {
				return err
			}
		default:
			p.ctl.Unlock()
			return playbackErr("drain", int(code))
		}
	}
}

// finishDrain prepares the PCM after a drain and releases ctl.
func (p *alsaPlaybackPCM) finishDrain() error {
	code := int(p.api.prepare(p.handle))
	if code >= 0 {
		p.tailPending, p.written = 0, false
	}
	p.ctl.Unlock()
	return playbackErr("prepare after drain", code)
}

// writeSilence writes the drain padding that the queue still lacks. A fallback
// pause drops the padding, so each round computes what is missing.
func (p *alsaPlaybackPCM) writeSilence(ctx context.Context, gen uint64) error {
	if p.tail <= 0 {
		p.ctl.Lock()
		p.written = false
		p.ctl.Unlock()
		return nil
	}
	size := p.api.toBytes(p.handle, p.tail)
	if size <= 0 {
		return playbackErr("size drain silence", min(size, -int(syscall.EINVAL)))
	}
	silence := make([]byte, size)
	if code := p.api.silence(int32(p.sample), unsafe.Pointer(&silence[0]), uint(p.tail*p.channels)); code < 0 {
		return playbackErr("fill drain silence", int(code))
	}
	for {
		if err := p.enter(gen); err != nil {
			return err
		}
		if !p.written || p.tailPending >= int64(p.tail) {
			p.written = false
			p.ctl.Unlock()
			return nil
		}
		need := p.tail - int(p.tailPending)
		p.ctl.Unlock()
		if _, err := p.write(ctx, gen, unsafe.Pointer(&silence[0]), need, true); err != nil {
			return err
		}
	}
}

// close releases the handle once. Later calls on the PCM return os.ErrClosed.
func (p *alsaPlaybackPCM) close() error {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	p.wakeAll()
	return playbackErr("close", int(p.api.close(p.handle)))
}

func waitPlaybackRetry(ctx context.Context) error {
	timer := time.NewTimer(playbackWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// sleepPlayback waits one playbackWait, or until wake closes or ctx ends.
func sleepPlayback(ctx context.Context, wake <-chan struct{}) error {
	timer := time.NewTimer(playbackWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-wake:
		return nil
	case <-timer.C:
		return nil
	}
}

func playbackErr(op string, code int) error {
	if code >= 0 {
		return nil
	}
	return fmt.Errorf("%s ALSA playback PCM: %w", op, syscall.Errno(-code))
}
