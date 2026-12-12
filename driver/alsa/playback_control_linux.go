//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// pauseMode records how the current pause stopped the device.
type pauseMode uint8

const (
	pauseFlag     pauseMode = iota // only marked: nothing was running
	pauseHardware                  // snd_pcm_pause
	pauseFallback                  // snd_pcm_drop and replay at resume
)

// frameRing keeps the newest frames written to the device, up to its size.
type frameRing struct {
	buf   []byte
	frame int // bytes per frame
	start int // index of the oldest byte
	size  int // bytes held
}

func newFrameRing(frames, frameBytes int) frameRing {
	return frameRing{buf: make([]byte, frames*frameBytes), frame: frameBytes}
}

func (r *frameRing) frames() int {
	if r.frame == 0 {
		return 0
	}
	return r.size / r.frame
}

func (r *frameRing) reset() { r.start, r.size = 0, 0 }

// write appends whole frames, dropping the oldest when the ring is full.
func (r *frameRing) write(data []byte) {
	capacity := len(r.buf)
	if capacity == 0 {
		return
	}
	if len(data) >= capacity {
		copy(r.buf, data[len(data)-capacity:])
		r.start, r.size = 0, capacity
		return
	}
	end := (r.start + r.size) % capacity
	n := copy(r.buf[end:], data)
	copy(r.buf, data[n:])
	r.size += len(data)
	if r.size > capacity {
		r.start = (r.start + r.size - capacity) % capacity
		r.size = capacity
	}
}

// last returns a copy of the newest n frames, oldest first.
func (r *frameRing) last(n int) []byte {
	n = min(n, r.frames()) * r.frame
	out := make([]byte, n)
	if n == 0 {
		return out
	}
	from := (r.start + r.size - n) % len(r.buf)
	k := copy(out, r.buf[from:])
	copy(out[k:], r.buf)
	return out
}

func (p *alsaPlaybackPCM) delayDuration(frames int64) time.Duration {
	if p.rate <= 0 {
		return 0
	}
	return time.Duration(frames) * time.Second / time.Duration(p.rate)
}

// delayLocked calls snd_pcm_delay. ctl is held.
func (p *alsaPlaybackPCM) delayLocked() (int64, error) {
	var frames int64
	var pin runtime.Pinner
	pin.Pin(&frames)
	defer pin.Unpin()
	if code := p.api.delay(p.handle, &frames); code < 0 {
		return 0, syscall.Errno(-code)
	}
	return max(frames, 0), nil
}

// positionLocked reads the played user frames and the delay. ctl is held.
// An underrun means everything written has played.
func (p *alsaPlaybackPCM) positionLocked() (int64, time.Duration, error) {
	delay, err := p.delayLocked()
	if err != nil {
		if !errors.Is(err, syscall.EPIPE) {
			return 0, 0, fmt.Errorf("read delay of ALSA playback PCM: %w", err)
		}
		delay = 0
	}
	played := max(p.userFrames-max(0, delay-p.tailPending), 0, p.lastPos)
	p.lastPos = played
	return played, p.delayDuration(delay), nil
}

func (p *alsaPlaybackPCM) position() (int64, time.Duration, error) {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	if p.closed {
		return 0, 0, os.ErrClosed
	}
	if p.paused {
		return p.pausedPos, p.pausedDelay, nil
	}
	return p.positionLocked()
}

// setPausedLocked marks the stream paused and freezes the position.
func (p *alsaPlaybackPCM) setPausedLocked(mode pauseMode, pos int64, delay time.Duration) {
	p.paused, p.pauseMode = true, mode
	p.pausedPos, p.pausedDelay = pos, delay
	p.lastPos = max(p.lastPos, pos)
	p.wakeAll()
}

func (p *alsaPlaybackPCM) pause() error {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	if p.paused {
		return nil
	}
	switch state := p.api.state(p.handle); state {
	case pcmStateRunning, pcmStateDraining:
		if state == pcmStateRunning && p.canPause && !p.forceFallback {
			if done, err := p.pauseHardwareLocked(); done || err != nil {
				return err
			}
		}
		return p.pauseFallbackLocked()
	case pcmStateXRun:
		return p.pauseAfterUnderrunLocked()
	default:
		// Prepared or not yet configured: nothing is playing, so only mark it.
		pos, delay, err := p.positionLocked()
		if err != nil {
			pos, delay = p.lastPos, 0
		}
		p.setPausedLocked(pauseFlag, pos, delay)
		return nil
	}
}

// pauseAfterUnderrunLocked recovers an underrun that came before the pause.
func (p *alsaPlaybackPCM) pauseAfterUnderrunLocked() error {
	if code := int(p.api.prepare(p.handle)); code < 0 {
		return playbackErr("recover from underrun", code)
	}
	p.xruns.Add(1)
	p.tailPending = 0
	pos, delay, err := p.positionLocked()
	if err != nil {
		pos, delay = p.lastPos, 0
	}
	p.setPausedLocked(pauseFlag, pos, delay)
	return nil
}

// pauseHardwareLocked tries snd_pcm_pause. It reports false, without error,
// when the call fails and the fallback should run.
func (p *alsaPlaybackPCM) pauseHardwareLocked() (bool, error) {
	pos, delay, err := p.positionLocked()
	if err != nil {
		return false, err
	}
	if p.api.pause(p.handle, 1) < 0 {
		return false, nil
	}
	p.setPausedLocked(pauseHardware, pos, delay)
	return true, nil
}

// pauseFallbackLocked stops the device by dropping its queue. It keeps the
// newest queued user frames from the ring for Resume to write back. A prepared
// PCM that has not started cannot underrun.
func (p *alsaPlaybackPCM) pauseFallbackLocked() error {
	delay, err := p.delayLocked()
	if errors.Is(err, syscall.EPIPE) {
		return p.pauseAfterUnderrunLocked()
	}
	if err != nil {
		return fmt.Errorf("read delay of ALSA playback PCM: %w", err)
	}
	queued := max(0, delay-p.tailPending)
	n := min(queued, int64(p.ring.frames()))
	var replay []byte
	if n > 0 {
		replay = p.ring.last(int(n))
	}
	if code := int(p.api.drop(p.handle)); code < 0 {
		return playbackErr("pause by dropping", code)
	}
	if code := int(p.api.prepare(p.handle)); code < 0 {
		return playbackErr("prepare after pause", code)
	}
	// The padding went with the queue. Frames queued but not in the ring count
	// as played, so the position never goes back.
	if p.tailPending > 0 && n > 0 {
		p.written = true
	}
	p.tailPending = 0
	p.userFrames -= n
	p.replay = replay
	p.setPausedLocked(pauseFallback, max(p.lastPos, p.userFrames), p.delayDuration(delay))
	return nil
}

const (
	resumeTimeout  = 5 * time.Second
	resumeAttempts = 50
)

func (p *alsaPlaybackPCM) resume() error {
	p.ctl.Lock()
	if p.closed {
		p.ctl.Unlock()
		return os.ErrClosed
	}
	if !p.paused {
		p.ctl.Unlock()
		return nil
	}
	switch p.pauseMode {
	case pauseHardware:
		return p.resumeHardware(p.gen)
	case pauseFallback:
		return p.resumeFallback(p.gen)
	}
	p.paused = false
	p.wakeAll()
	p.ctl.Unlock()
	return nil
}

// resumeErr hides ErrDropped: a drop that ends the pause also ends the resume.
func resumeErr(err error) error {
	if errors.Is(err, ErrDropped) {
		return nil
	}
	return err
}

// resumeHardware calls snd_pcm_pause(0). ctl is held and released on return.
func (p *alsaPlaybackPCM) resumeHardware(gen uint64) error {
	code := int(p.api.pause(p.handle, 0))
	if code == -int(syscall.ESTRPIPE) {
		p.ctl.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), resumeTimeout)
		err := p.recoverSuspend(ctx, gen, false)
		cancel()
		if err != nil {
			return resumeErr(err)
		}
		if err := p.enter(gen); err != nil {
			return resumeErr(err)
		}
		if !p.paused {
			p.ctl.Unlock()
			return nil
		}
		code = int(p.api.pause(p.handle, 0))
	}
	if code < 0 {
		switch p.api.state(p.handle) {
		case pcmStateRunning, pcmStateDraining:
			// Already playing again.
		case pcmStatePaused:
			p.ctl.Unlock()
			return playbackErr("resume", code)
		default:
			// The PCM left PAUSED, for example by a suspend. Its queue is gone.
			if prepared := int(p.api.prepare(p.handle)); prepared < 0 {
				p.ctl.Unlock()
				return playbackErr("prepare after pause", prepared)
			}
			p.tailPending = 0
		}
	}
	p.paused = false
	p.wakeAll()
	p.ctl.Unlock()
	return nil
}

// resumeFallback writes the replay frames into the empty, prepared PCM.
// ctl is held and released on return.
func (p *alsaPlaybackPCM) resumeFallback(gen uint64) error {
	attempts := 0
	for len(p.replay) > 0 {
		frames := len(p.replay) / p.frameBytes
		var pin runtime.Pinner
		pin.Pin(&p.replay[0])
		code := p.api.writei(p.handle, unsafe.Pointer(&p.replay[0]), uint(frames))
		pin.Unpin()
		switch {
		case code > 0:
			p.replay = p.replay[code*p.frameBytes:]
			p.userFrames += int64(code)
		case code == -int(syscall.EINTR):
		case code == 0 || code == -int(syscall.EAGAIN):
			if attempts++; attempts > resumeAttempts {
				p.ctl.Unlock()
				return playbackErr("replay after pause", -int(syscall.EAGAIN))
			}
			p.ctl.Unlock()
			p.api.wait(p.handle, int32(playbackWait/time.Millisecond))
			if err := p.enter(gen); err != nil {
				return resumeErr(err)
			}
			if !p.paused {
				p.ctl.Unlock()
				return nil
			}
		case code == -int(syscall.EPIPE):
			p.xruns.Add(1)
			if prepared := int(p.api.prepare(p.handle)); prepared < 0 {
				p.ctl.Unlock()
				return playbackErr("recover from underrun", prepared)
			}
		case code == -int(syscall.ESTRPIPE):
			p.ctl.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), resumeTimeout)
			err := p.recoverSuspend(ctx, gen, true)
			cancel()
			if err != nil {
				return resumeErr(err)
			}
			if err := p.enter(gen); err != nil {
				return resumeErr(err)
			}
			if !p.paused {
				p.ctl.Unlock()
				return nil
			}
		default:
			p.ctl.Unlock()
			return playbackErr("replay after pause", code)
		}
	}
	p.replay = nil
	p.paused = false
	p.wakeAll()
	p.ctl.Unlock()
	return nil
}

func (p *alsaPlaybackPCM) drop() error {
	p.ctl.Lock()
	defer p.ctl.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	if code := int(p.api.drop(p.handle)); code < 0 {
		return playbackErr("drop", code)
	}
	// Every write and drain that started earlier now fails with ErrDropped.
	p.gen++
	p.paused, p.pauseMode = false, pauseFlag
	p.replay = nil
	p.ring.reset()
	p.userFrames, p.tailPending, p.lastPos = 0, 0, 0
	p.pausedPos, p.pausedDelay = 0, 0
	p.written = false
	p.wakeAll()
	return playbackErr("prepare after drop", int(p.api.prepare(p.handle)))
}
