//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// The capture path follows the alsa-lib PCM interface,
// https://www.alsa-project.org/alsa-doc/alsa-lib/group___p_c_m.html:
//
//   - snd_pcm_readi on a nonblocking PCM returns the frames that are ready, or
//     -EAGAIN when there are none. -EPIPE reports an overrun, and -ESTRPIPE a
//     suspended device.
//   - snd_pcm_avail_update returns the frames ready to read, updating the
//     application view of the hardware pointer. It returns -EPIPE after an
//     overrun, when the PCM is in the XRUN state.
//   - snd_pcm_wait waits until the PCM is ready, for at most the given
//     milliseconds. It returns 1 when ready and 0 on timeout.
//   - snd_pcm_start starts a PREPARED stream. snd_pcm_prepare returns an XRUN
//     stream to PREPARED, and snd_pcm_drop stops a stream and discards its
//     pending frames.
//   - snd_pcm_forward moves the application pointer ahead by the given frames,
//     so those frames are skipped. Not every PCM supports it.
//   - snd_pcm_hw_params_set_buffer_size_near and the period size fix the
//     buffer, and snd_pcm_sw_params_set_avail_min sets the frames that must be
//     ready before a wait returns.

const captureWait = 20 * time.Millisecond

// captureBufferPeriods is the buffer size in periods.
const captureBufferPeriods = 8

// CaptureDevices lists ALSA PCM names advertised for capture, including
// plugins such as default and loopbacks.
func CaptureDevices(ctx context.Context) (_ []CaptureDevice, err error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api, err := loadPlaybackAPI()
	if err != nil {
		return nil, err
	}
	var hints *unsafe.Pointer
	if code := api.nameHint(-1, "pcm", &hints); code < 0 {
		return nil, fmt.Errorf("list ALSA PCM names: %w", syscall.Errno(-code))
	}
	if hints == nil {
		return nil, nil
	}
	defer func() {
		if code := api.freeNameHint(hints); code < 0 {
			err = errors.Join(err, fmt.Errorf("release ALSA PCM names: %w", syscall.Errno(-code)))
		}
	}()

	var devices []CaptureDevice
	seen := make(map[string]bool)
	// ALSA returns an array of pointers terminated by a nil pointer.
	for slot := hints; *slot != nil; slot = (*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(slot), unsafe.Sizeof(*slot))) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// A missing IOID means the PCM works in both directions.
		direction := api.nameHintValue(*slot, "IOID")
		if direction != "" && direction != "Input" {
			continue
		}
		name := api.nameHintValue(*slot, "NAME")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		devices = append(devices, CaptureDevice{
			Name:        name,
			Description: api.nameHintValue(*slot, "DESC"),
		})
	}
	return devices, ctx.Err()
}

type alsaCapturePCM struct {
	api    *playbackAPI
	handle uintptr

	// Set by configure and read-only afterward.
	bufferFrames int
	periodFrames int
	// lagFrames is the backlog above which the reader skips ahead: the buffer
	// less one period, or the whole buffer when that leaves under a period.
	lagFrames int

	lost atomic.Int64

	// closing is set before close waits for rd, so a blocked read sees it at
	// its next wait slice. done is closed with it.
	closing atomic.Bool
	done    chan struct{}

	// rd is held for the duration of a read and by close. A read never touches
	// the handle after close took rd, because it checks closing under rd.
	rd sync.Mutex
	// released reports that the handle is closed. Guarded by rd.
	released bool
}

func openCapturePCM(ctx context.Context, config CaptureConfig, encoding audio.Encoding) (_ capturePCM, _ audio.Format, err error) {
	api, err := loadPlaybackAPI()
	if err != nil {
		return nil, audio.Format{}, err
	}

	// Keep FFI output variables alive and stationary until configuration returns.
	var handle uintptr
	var pin runtime.Pinner
	pin.Pin(&handle)
	defer pin.Unpin()

	if code := api.open(&handle, config.Device, pcmCapture, pcmNonblock); code < 0 {
		return nil, audio.Format{}, fmt.Errorf("open ALSA capture PCM %q: %w", config.Device, syscall.Errno(-code))
	}
	p := &alsaCapturePCM{api: api, handle: handle, done: make(chan struct{})}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.close())
		}
	}()

	rate, channels, err := p.configure(ctx, config, playbackSampleFormat(encoding))
	if err != nil {
		return nil, audio.Format{}, fmt.Errorf("configure ALSA capture PCM %q: %w", config.Device, err)
	}
	layout, _, err := pcmChannelLayout(api, handle, channels)
	if err != nil {
		// A PCM may report a map that this package cannot represent. Mono and
		// stereo have an obvious order, so use it.
		switch channels {
		case 1:
			layout = audio.Layout{audio.Mono}
		case 2:
			layout = audio.Layout{audio.FrontLeft, audio.FrontRight}
		default:
			return nil, audio.Format{}, fmt.Errorf("read ALSA capture PCM %q channel map: %w", config.Device, err)
		}
	}
	if code := api.start(handle); code < 0 {
		return nil, audio.Format{}, captureErr("start", int(code))
	}
	return p, audio.Format{RateHz: rate, Layout: layout, Encoding: encoding}, nil
}

func (p *alsaCapturePCM) configure(ctx context.Context, config CaptureConfig, sample sampleFormat) (int, int, error) {
	api, handle := p.api, p.handle
	var hw, sw uintptr
	var buffer uint
	channels := uint32(config.Channels)
	rate := uint32(config.RateHz)
	period := uint(max(1, config.RateHz/100))
	var pin runtime.Pinner
	pin.Pin(&hw)
	pin.Pin(&sw)
	pin.Pin(&rate)
	pin.Pin(&period)
	pin.Pin(&buffer)
	pin.Pin(&channels)
	defer pin.Unpin()

	// On the supported 64-bit ABIs snd_pcm_uframes_t is unsigned long.
	if code := api.hwAlloc(&hw); code < 0 {
		return 0, 0, captureErr("allocate hardware parameters", int(code))
	}
	defer api.hwFree(hw)
	if code := api.swAlloc(&sw); code < 0 {
		return 0, 0, captureErr("allocate software parameters", int(code))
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
			"select channel count",
			func() int32 {
				if channels == 0 {
					var most uint32
					if code := api.hwGetChannelsMax(hw, &most); code < 0 {
						return code
					}
					channels = 2
					if most < 2 {
						channels = 1
					}
				}
				return api.hwSetChannels(handle, hw, channels)
			},
		},
		{
			"select sample rate",
			func() int32 { return api.hwSetRateNear(handle, hw, &rate, nil) },
		},
		{
			"select period",
			func() int32 { return api.hwSetPeriodNear(handle, hw, &period, nil) },
		},
		{
			"select buffer size",
			func() int32 {
				buffer = min(period, math.MaxUint/captureBufferPeriods) * captureBufferPeriods
				return api.hwSetBufferNear(handle, hw, &buffer)
			},
		},
		{
			"apply hardware parameters",
			func() int32 { return api.hwApply(handle, hw) },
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
				if rate == 0 || period == 0 || period > math.MaxInt || buffer < period || buffer > math.MaxInt {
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
			"apply software parameters",
			func() int32 { return api.swApply(handle, sw) },
		},
	}
	for _, step := range setup {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if code := step.call(); code < 0 {
			return 0, 0, captureErr(step.op, int(code))
		}
	}
	p.bufferFrames, p.periodFrames = int(buffer), int(period)
	p.lagFrames = p.bufferFrames - p.periodFrames
	if p.lagFrames < p.periodFrames {
		p.lagFrames = p.bufferFrames
	}
	return int(rate), int(channels), nil
}

func (p *alsaCapturePCM) dropped() int64 { return p.lost.Load() }

// readFrames reads up to count frames into frames. It holds rd for the whole
// call, so close cannot release the handle under a wait.
func (p *alsaCapturePCM) readFrames(ctx context.Context, frames unsafe.Pointer, count int) (int, error) {
	p.rd.Lock()
	defer p.rd.Unlock()
	// A call skips ahead at most once. A PCM that reports a full buffer at
	// all times, such as a null device without a clock, then still delivers
	// frames instead of skipping forever.
	skipped := false
	for {
		if p.closing.Load() {
			return 0, io.EOF
		}
		if err := context.Cause(ctx); err != nil {
			return 0, err
		}
		avail := p.api.availUpdate(p.handle)
		switch {
		case avail == -int(syscall.EPIPE):
			if err := p.overrun(); err != nil {
				return 0, err
			}
			continue
		case avail == -int(syscall.ESTRPIPE):
			if err := p.recoverSuspend(ctx); err != nil {
				return 0, err
			}
			continue
		case avail == -int(syscall.EINTR):
			continue
		case avail < 0:
			return 0, captureErr("query available frames of", avail)
		case avail > p.lagFrames && !skipped:
			skipped = true
			if err := p.skip(avail); err != nil {
				return 0, err
			}
			continue
		}

		if avail > 0 {
			code := p.api.readi(p.handle, frames, uint(min(count, avail)))
			if code > 0 {
				return code, nil
			}
			switch code {
			case 0, -int(syscall.EAGAIN), -int(syscall.EINTR):
			case -int(syscall.EPIPE):
				if err := p.overrun(); err != nil {
					return 0, err
				}
				continue
			case -int(syscall.ESTRPIPE):
				if err := p.recoverSuspend(ctx); err != nil {
					return 0, err
				}
				continue
			default:
				return 0, captureErr("read", code)
			}
		} else if p.api.state(p.handle) == pcmStatePrepared {
			// A stream that was stopped, such as by a failed recovery, does
			// not record, and waiting on it never returns ready.
			if code := p.api.start(p.handle); code < 0 && code != -int32(syscall.EBADFD) {
				return 0, captureErr("start", int(code))
			}
		}

		switch code := int(p.api.wait(p.handle, int32(captureWait/time.Millisecond))); code {
		case -int(syscall.EPIPE):
			if err := p.overrun(); err != nil {
				return 0, err
			}
		case -int(syscall.ESTRPIPE):
			if err := p.recoverSuspend(ctx); err != nil {
				return 0, err
			}
		case -int(syscall.EINTR):
		default:
			if code < 0 {
				return 0, captureErr("wait on", code)
			}
		}
	}
}

// overrun recovers from -EPIPE: the device wrote past the reader, so the
// whole buffer was overwritten and its content is gone. The loss is counted as
// one buffer, because the PCM does not say how much more was lost while the
// reader was away. prepare and start then record fresh audio.
func (p *alsaCapturePCM) overrun() error {
	p.lost.Add(int64(p.bufferFrames))
	return p.restart()
}

// restart prepares a stopped or overrun stream and starts it.
func (p *alsaCapturePCM) restart() error {
	if code := p.api.prepare(p.handle); code < 0 {
		return captureErr("recover from overrun of", int(code))
	}
	if code := p.api.start(p.handle); code < 0 && code != -int32(syscall.EBADFD) {
		return captureErr("restart", int(code))
	}
	return nil
}

// skip discards avail frames of backlog so the next read returns the newest
// audio. snd_pcm_forward moves the application pointer and reports the frames
// skipped. A PCM without it, or that refuses it, is dropped and restarted,
// which discards everything pending.
func (p *alsaCapturePCM) skip(avail int) error {
	if p.api.forward != nil {
		if n := p.api.forward(p.handle, uint(avail)); n > 0 {
			p.lost.Add(int64(n))
			return nil
		}
	}
	p.lost.Add(int64(avail))
	if code := p.api.drop(p.handle); code < 0 {
		return captureErr("drop backlog of", int(code))
	}
	return p.restart()
}

// recoverSuspend resumes a suspended PCM, and falls back to prepare and start
// when the device cannot resume. Rd is held.
func (p *alsaCapturePCM) recoverSuspend(ctx context.Context) error {
	for {
		switch code := p.api.resume(p.handle); code {
		case 0:
			return nil
		case -int32(syscall.EINTR):
			continue
		case -int32(syscall.EAGAIN):
			timer := time.NewTimer(captureWait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return context.Cause(ctx)
			case <-p.done:
				timer.Stop()
				return io.EOF
			case <-timer.C:
			}
			continue
		}
		return p.restart()
	}
}

// close wakes a blocked read, waits for it to return, and releases the handle
// once. A read that was waiting returns io.EOF within one wait slice.
func (p *alsaCapturePCM) close() error {
	if p.closing.CompareAndSwap(false, true) {
		close(p.done)
	}
	p.rd.Lock()
	defer p.rd.Unlock()
	if p.released {
		return nil
	}
	p.released = true
	return captureErr("close", int(p.api.close(p.handle)))
}

func captureErr(op string, code int) error {
	if code >= 0 {
		return nil
	}
	return fmt.Errorf("%s ALSA capture PCM: %w", op, syscall.Errno(-code))
}
