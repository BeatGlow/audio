//go:build linux && (amd64 || arm64)

package alsa

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// The fake device follows the documented semantics of the alsa-lib PCM
// interface, https://www.alsa-project.org/alsa-doc/alsa-lib/group___p_c_m.html:
//
//   - snd_pcm_readi on a nonblocking PCM returns the ready frames, -EAGAIN when
//     there are none and -EPIPE after an overrun.
//   - snd_pcm_avail_update returns the ready frames, and -EPIPE in the XRUN
//     state. A stream enters XRUN when the buffer is full, because the default
//     stop threshold of a capture stream is the buffer size.
//   - snd_pcm_prepare returns an XRUN or SETUP stream to PREPARED, and
//     snd_pcm_start moves PREPARED to RUNNING. snd_pcm_drop stops the stream
//     and discards pending frames.
//   - snd_pcm_forward skips ready frames and returns how many it skipped.
//   - snd_pcm_wait returns 1 when ready and 0 on timeout.
//
// Frame n carries the value n on the left channel and -n on the right.
type fakeCapture struct {
	mu       sync.Mutex
	state    int32
	buffer   int
	queue    []int16 // interleaved, two channels
	next     int16   // value of the next pushed frame
	canSkip  bool
	closes   int
	waits    atomic.Int64
	forwards int
	starts   int
}

const fakeCapSetup = 1

func newFakeCapture(buffer int, canSkip bool) *fakeCapture {
	return &fakeCapture{state: pcmStateRunning, buffer: buffer, canSkip: canSkip}
}

// push records n frames, as the hardware does while nobody reads.
func (d *fakeCapture) push(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state != pcmStateRunning {
		return
	}
	for range n {
		d.next++
		d.queue = append(d.queue, d.next, -d.next)
	}
	if len(d.queue)/2 >= d.buffer {
		d.state = pcmStateXRun
	}
}

func (d *fakeCapture) api() *playbackAPI {
	api := &playbackAPI{
		availUpdate: func(uintptr) int {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.state == pcmStateXRun {
				return -int(syscall.EPIPE)
			}
			return len(d.queue) / 2
		},
		readi: func(_ uintptr, data unsafe.Pointer, frames uint) int {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.state == pcmStateXRun {
				return -int(syscall.EPIPE)
			}
			n := min(int(frames), len(d.queue)/2)
			if n == 0 {
				return -int(syscall.EAGAIN)
			}
			copy(unsafe.Slice((*int16)(data), n*2), d.queue)
			d.queue = d.queue[n*2:]
			return n
		},
		wait: func(uintptr, int32) int32 {
			d.waits.Add(1)
			time.Sleep(time.Millisecond) // device time, not a synchronization point
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.state == pcmStateXRun {
				return -int32(syscall.EPIPE)
			}
			if len(d.queue) > 0 {
				return 1
			}
			return 0
		},
		state: func(uintptr) int32 { d.mu.Lock(); defer d.mu.Unlock(); return d.state },
		prepare: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.state, d.queue = pcmStatePrepared, nil
			return 0
		},
		start: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.state != pcmStatePrepared {
				return -int32(syscall.EBADFD)
			}
			d.state = pcmStateRunning
			d.starts++
			return 0
		},
		drop: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.state, d.queue = fakeCapSetup, nil
			return 0
		},
		close: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.closes++
			return 0
		},
	}
	if d.canSkip {
		api.forward = func(_ uintptr, frames uint) int {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.forwards++
			n := min(int(frames), len(d.queue)/2)
			d.queue = d.queue[n*2:]
			return n
		}
	}
	return api
}

// afterRecovery waits until the reader has recovered from a lag or an
// overrun: it counted a loss and the stream records again.
func (d *fakeCapture) afterRecovery(c *Capture[int16]) {
	for {
		d.mu.Lock()
		ready := d.state == pcmStateRunning && (d.starts > 0 || d.forwards > 0)
		d.mu.Unlock()
		if ready && c.Dropped() > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

const (
	fakeCapBuffer = 400
	fakeCapPeriod = 50
)

func newFakeCaptureStream(t *testing.T, canSkip bool) (*Capture[int16], *fakeCapture) {
	t.Helper()
	d := newFakeCapture(fakeCapBuffer, canSkip)
	pcm := &alsaCapturePCM{
		api:          d.api(),
		handle:       1,
		bufferFrames: fakeCapBuffer,
		periodFrames: fakeCapPeriod,
		lagFrames:    fakeCapBuffer - fakeCapPeriod,
		done:         make(chan struct{}),
	}
	c := &Capture[int16]{
		pcm:    pcm,
		format: audio.Format{RateHz: 48000, Layout: audio.Layout{audio.FrontLeft, audio.FrontRight}, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		packed: make([]int16, 4096*2),
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, d
}

func captureBuf(frames int) audio.Buffer[int16] { return audio.NewBuffer[int16](2, frames) }

func TestCaptureReadFrames(t *testing.T) {
	c, d := newFakeCaptureStream(t, true)
	d.push(100)
	dst := captureBuf(64)
	n, err := c.ReadFrames(dst)
	if err != nil || n != 64 {
		t.Fatalf("ReadFrames = %d, %v; want 64, nil", n, err)
	}
	for i := range n {
		if dst[0][i] != int16(i+1) || dst[1][i] != -int16(i+1) {
			t.Fatalf("frame %d = %d, %d; want %d, %d", i, dst[0][i], dst[1][i], i+1, -(i + 1))
		}
	}
	n, err = c.ReadFrames(dst)
	if err != nil || n != 36 || dst[0][0] != 65 {
		t.Fatalf("second ReadFrames = %d, %v, first %d; want 36, nil, 65", n, err, dst[0][0])
	}
	if got := c.Dropped(); got != 0 {
		t.Fatalf("Dropped = %d, want 0", got)
	}
}

func TestCaptureReadRejectsWrongChannels(t *testing.T) {
	c, _ := newFakeCaptureStream(t, true)
	if _, err := c.ReadFrames(audio.NewBuffer[int16](1, 8)); err == nil {
		t.Fatal("ReadFrames accepted a mono buffer for a stereo capture")
	}
	if _, err := c.ReadFramesContext(nil, captureBuf(8)); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // nil context is the case under test
		t.Fatalf("nil context error = %v, want ErrNilContext", err)
	}
}

func TestCaptureContextCancelReleasesBlockedRead(t *testing.T) {
	c, d := newFakeCaptureStream(t, true)
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stop listening")
	type result struct {
		n   int
		err error
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		n, err := c.ReadFramesContext(ctx, captureBuf(64))
		done <- result{n, err, time.Now()}
	}()
	for d.waits.Load() == 0 { // the read is blocked in a wait
		time.Sleep(time.Millisecond)
	}
	canceled := time.Now()
	cancel(cause)
	select {
	case r := <-done:
		if r.n != 0 || !errors.Is(r.err, cause) {
			t.Fatalf("read = %d, %v; want 0, %v", r.n, r.err, cause)
		}
		if late := r.at.Sub(canceled); late > 200*time.Millisecond {
			t.Fatalf("read returned %v after cancel, want under 200 ms", late)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked read ignored the context")
	}
}

func TestCaptureCloseWakesBlockedRead(t *testing.T) {
	c, d := newFakeCaptureStream(t, true)
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := c.ReadFrames(captureBuf(64))
		done <- result{n, err}
	}()
	for d.waits.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	closed := time.Now()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.n != 0 || !errors.Is(r.err, io.EOF) {
			t.Fatalf("read = %d, %v; want 0, io.EOF", r.n, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not wake the blocked read")
	}
	if late := time.Since(closed); late > 200*time.Millisecond {
		t.Fatalf("Close and wake took %v, want under 200 ms", late)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	d.mu.Lock()
	closes := d.closes
	d.mu.Unlock()
	if closes != 1 {
		t.Fatalf("PCM closed %d times, want 1", closes)
	}
	if _, err := c.ReadFrames(captureBuf(8)); !errors.Is(err, io.EOF) {
		t.Fatalf("read after Close = %v, want io.EOF", err)
	}
}

// A reader that falls behind by more than the buffer less one period skips
// to the newest audio, and the skipped frames are counted.
func TestCaptureLagSkipsToNewest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		canSkip bool
	}{
		{"forward", true},
		{"drop and restart", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, d := newFakeCaptureStream(t, tc.canSkip)
			// 380 frames are ready: above 350 (buffer less a period), below
			// 400, so the device has not overrun yet.
			d.push(380)
			done := make(chan struct{})
			go func() {
				defer close(done)
				d.afterRecovery(c)
				d.push(30)
			}()
			dst := captureBuf(64)
			n, err := c.ReadFrames(dst)
			<-done
			if err != nil || n == 0 {
				t.Fatalf("read after lag = %d, %v", n, err)
			}
			if got := c.Dropped(); got != 380 {
				t.Fatalf("Dropped = %d, want 380", got)
			}
			if dst[0][0] <= 380 {
				t.Fatalf("first frame after lag is %d, want newer than 380", dst[0][0])
			}
			if tc.canSkip {
				d.mu.Lock()
				forwards := d.forwards
				d.mu.Unlock()
				if forwards != 1 {
					t.Fatalf("forward called %d times, want 1", forwards)
				}
			}
		})
	}
}

// An -EPIPE overrun loses the buffer. The loss counts one buffer, the stream
// restarts, and the read that saw it succeeds without an error.
func TestCaptureOverrunRecovers(t *testing.T) {
	c, d := newFakeCaptureStream(t, true)
	d.push(fakeCapBuffer + 10) // the device runs out of buffer: XRUN
	go func() {
		d.afterRecovery(c)
		d.push(25)
	}()
	dst := captureBuf(64)
	n, err := c.ReadFrames(dst)
	if err != nil || n == 0 {
		t.Fatalf("read after overrun = %d, %v; want frames and no error", n, err)
	}
	if got := c.Dropped(); got != fakeCapBuffer {
		t.Fatalf("Dropped = %d, want the buffer size %d", got, fakeCapBuffer)
	}
	if dst[0][0] <= fakeCapBuffer {
		t.Fatalf("first frame after overrun is %d, want newer than the lost audio", dst[0][0])
	}
}

func TestCaptureSignExtends24Bit(t *testing.T) {
	d := newFakeCapture(fakeCapBuffer, true)
	api := d.api()
	api.readi = func(_ uintptr, data unsafe.Pointer, frames uint) int {
		// S24_LE leaves the upper byte undefined: 0x7f here, with a negative
		// 24-bit value below it.
		samples := unsafe.Slice((*int32)(data), frames*2)
		for i := range samples {
			samples[i] = 0x7fff_ff00 | int32(i)
		}
		return int(frames)
	}
	api.availUpdate = func(uintptr) int { return 8 }
	c := &Capture[int32]{
		pcm:    &alsaCapturePCM{api: api, handle: 1, bufferFrames: fakeCapBuffer, periodFrames: fakeCapPeriod, lagFrames: 350, done: make(chan struct{})},
		format: audio.Format{RateHz: 48000, Layout: audio.Layout{audio.FrontLeft, audio.FrontRight}, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}},
		packed: make([]int32, 4096*2),
		sign24: true,
	}
	t.Cleanup(func() { _ = c.Close() })
	dst := audio.NewBuffer[int32](2, 4)
	if n, err := c.ReadFrames(dst); err != nil || n != 4 {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	// The 24-bit pattern 0xffff00 | i is negative: -256 + i.
	if want := int32(-256); dst[0][0] != want {
		t.Fatalf("sample = %d, want %d", dst[0][0], want)
	}
}

func TestCaptureEncoding(t *testing.T) {
	if e, err := captureEncoding[int16](0); err != nil || e != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		t.Fatalf("int16 = %+v, %v", e, err)
	}
	if e, err := captureEncoding[int32](24); err != nil || e != (audio.Encoding{Kind: audio.SignedPCM, Bits: 24}) {
		t.Fatalf("int32 at 24 = %+v, %v", e, err)
	}
	if e, err := captureEncoding[float32](0); err != nil || e != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		t.Fatalf("float32 = %+v, %v", e, err)
	}
	for _, bits := range []int{8, 24} {
		if _, err := captureEncoding[int16](bits); err == nil {
			t.Fatalf("int16 accepted %d bits", bits)
		}
	}
	if _, err := captureEncoding[float32](16); err == nil {
		t.Fatal("float32 accepted 16 bits")
	}
}

func TestOpenCaptureRejectsBadConfig(t *testing.T) {
	for name, config := range map[string]CaptureConfig{
		"negative rate":     {RateHz: -1},
		"too many channels": {Channels: maxPlaybackChannels + 1},
		"negative channels": {Channels: -1},
		"NUL in name":       {Device: "a\x00b"},
		"bad bits":          {Bits: 8},
	} {
		if _, err := OpenCapture[int16](t.Context(), config); err == nil {
			t.Errorf("%s: OpenCapture succeeded", name)
		}
	}
	if _, err := OpenCapture[int16](nil, CaptureConfig{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // nil context is the case under test
		t.Errorf("nil context error = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OpenCapture[int16](ctx, CaptureConfig{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context error = %v", err)
	}
}
