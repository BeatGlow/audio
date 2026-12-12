//go:build linux && (amd64 || arm64)

package alsa

import (
	"errors"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/BeatGlow/audio"
)

// The fake device follows the documented semantics of the alsa-lib PCM
// interface, https://www.alsa-project.org/alsa-doc/alsa-lib/pcm.html and
// https://www.alsa-project.org/alsa-doc/alsa-lib/group___p_c_m.html:
//
//   - snd_pcm_state_t: PREPARED holds queued frames until the start threshold
//     starts the stream (RUNNING); RUNNING underruns into XRUN; DRAINING ends in
//     SETUP; snd_pcm_pause moves RUNNING to PAUSED and back.
//   - snd_pcm_pause: "Pause/resume PCM"; it needs hardware support, which
//     snd_pcm_hw_params_can_pause reports. The hardware pointer stands still
//     while PAUSED, so no underrun can occur.
//   - snd_pcm_drop: "Stop a PCM dropping pending frames". The PCM leaves
//     RUNNING for SETUP, and snd_pcm_prepare makes it PREPARED again. A PREPARED
//     PCM that has not started cannot underrun.
//   - snd_pcm_delay: the frames between the application pointer and the
//     frame that is being heard, valid in RUNNING, PAUSED and PREPARED, and
//     -EPIPE in XRUN.
//   - snd_pcm_writei in nonblocking mode returns -EAGAIN when the buffer is full.
type fakeDevice struct {
	mu        sync.Mutex
	state     int32
	capacity  int // buffer size in frames
	threshold int // start threshold in frames
	queue     []int16
	played    []int16
	canPause  bool
	pauseErr  int32

	pauseCalls, dropCalls int
	inWait                chan struct{}
	drainStarted          chan struct{}
}

const (
	fakeSetup    = 1
	fakePrepared = pcmStatePrepared
	fakeRunning  = pcmStateRunning
	fakeXRun     = pcmStateXRun
	fakeDraining = pcmStateDraining
	fakePaused   = pcmStatePaused
)

func newFakeDevice(capacity, threshold int, canPause bool) *fakeDevice {
	return &fakeDevice{
		state: fakePrepared, capacity: capacity, threshold: threshold, canPause: canPause,
		inWait: make(chan struct{}, 1), drainStarted: make(chan struct{}, 64),
	}
}

func (d *fakeDevice) api() *playbackAPI {
	return &playbackAPI{
		writei: func(_ uintptr, data unsafe.Pointer, frames uint) int {
			d.mu.Lock()
			defer d.mu.Unlock()
			switch d.state {
			case fakeXRun:
				return -int(syscall.EPIPE)
			case fakePaused:
				return -int(syscall.EBADFD)
			}
			free := d.capacity - len(d.queue)/2
			if free == 0 {
				return -int(syscall.EAGAIN)
			}
			n := min(int(frames), free)
			d.queue = append(d.queue, unsafe.Slice((*int16)(data), n*2)...)
			if d.state == fakePrepared && len(d.queue)/2 >= d.threshold {
				d.state = fakeRunning
			}
			return n
		},
		wait: func(uintptr, int32) int32 {
			select {
			case d.inWait <- struct{}{}:
			default:
			}
			time.Sleep(time.Millisecond) // device time, not a synchronization point
			return 0
		},
		state: func(uintptr) int32 { d.mu.Lock(); defer d.mu.Unlock(); return d.state },
		prepare: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.state, d.queue = fakePrepared, nil
			return 0
		},
		drop: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.dropCalls++
			d.state, d.queue = fakeSetup, nil
			return 0
		},
		pause: func(_ uintptr, enable int32) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.pauseCalls++
			switch {
			case !d.canPause:
				return -int32(syscall.ENOSYS)
			case d.pauseErr != 0:
				return d.pauseErr
			case enable == 1 && d.state == fakeRunning:
				d.state = fakePaused
			case enable == 0 && d.state == fakePaused:
				d.state = fakeRunning
			default:
				return -int32(syscall.EBADFD)
			}
			return 0
		},
		delay: func(_ uintptr, out *int64) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.state == fakeXRun {
				return -int32(syscall.EPIPE)
			}
			*out = int64(len(d.queue) / 2)
			return 0
		},
		drain: func(uintptr) int32 {
			d.mu.Lock()
			defer d.mu.Unlock()
			if len(d.queue) == 0 {
				d.state = fakeSetup
				return 0
			}
			d.state = fakeDraining
			select {
			case d.drainStarted <- struct{}{}:
			default:
			}
			return -int32(syscall.EAGAIN)
		},
		toBytes: func(_ uintptr, frames int) int { return frames * 4 },
		silence: func(_ int32, data unsafe.Pointer, samples uint) int32 {
			for i := range unsafe.Slice((*int16)(data), samples) {
				unsafe.Slice((*int16)(data), samples)[i] = 7 // marks silence
			}
			return 0
		},
		close: func(uintptr) int32 { return 0 },
	}
}

// advance moves the hardware pointer by n frames. A paused or prepared PCM
// does not move. Running past the queue is an underrun, or the end of a drain.
func (d *fakeDevice) advance(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state != fakeRunning && d.state != fakeDraining {
		return
	}
	k := min(n, len(d.queue)/2)
	d.played = append(d.played, d.queue[:k*2]...)
	d.queue = d.queue[k*2:]
	switch {
	case d.state == fakeDraining && len(d.queue) == 0:
		d.state = fakeSetup
	case d.state == fakeRunning && k < n:
		d.state = fakeXRun
	}
}

// finishDrains plays out the queue whenever the device is draining, until stop closes.
func (d *fakeDevice) finishDrains(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		d.mu.Lock()
		draining := d.state == fakeDraining
		d.mu.Unlock()
		if draining {
			d.advance(1 << 20)
		}
		time.Sleep(time.Millisecond)
	}
}

func (d *fakeDevice) snapshot() (state int32, queued int, played []int16) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state, len(d.queue) / 2, slices.Clone(d.played)
}

type fakeConfig struct {
	capacity, threshold int
	ring                int // frames in the replay ring; zero means capacity
	tail                int
	canPause, fallback  bool
}

type fakeRig struct {
	dev     *fakeDevice
	pcm     *alsaPlaybackPCM
	play    *Playback[int16]
	blocked chan struct{} // one send per wait for a resume
}

func newFakeRig(t *testing.T, c fakeConfig) *fakeRig {
	t.Helper()
	dev := newFakeDevice(c.capacity, c.threshold, c.canPause)
	blocked := make(chan struct{}, 16)
	pcm := &alsaPlaybackPCM{
		api: dev.api(), channels: 2, tail: c.tail,
		rate: 48000, bufferFrames: c.capacity, frameBytes: 4, canPause: c.canPause,
		forceFallback: c.fallback,
		blocked: func() {
			select {
			case blocked <- struct{}{}:
			default:
			}
		},
	}
	pcm.ring = newFrameRing(cmpOr(c.ring, c.capacity), 4)
	play := newPlayback[int16](t.Context(), pcm, audio.Format{
		RateHz:   48000,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}, 16)
	t.Cleanup(func() { _ = play.Close() })
	return &fakeRig{dev: dev, pcm: pcm, play: play, blocked: blocked}
}

func cmpOr(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

// buffer returns n stereo frames numbered from+1, with the right channel negated.
func buffer(from, n int) audio.Buffer[int16] {
	left, right := make([]int16, n), make([]int16, n)
	for i := range n {
		left[i], right[i] = int16(from+i+1), -int16(from+i+1)
	}
	return audio.Buffer[int16]{left, right}
}

func interleaved(from, n int) []int16 {
	b := buffer(from, n)
	out := make([]int16, 0, 2*n)
	for i := range n {
		out = append(out, b[0][i], b[1][i])
	}
	return out
}

func silenceFrames(n int) []int16 {
	out := make([]int16, 2*n)
	for i := range out {
		out[i] = 7
	}
	return out
}

type writeResult struct {
	n   int
	err error
}

func (r *fakeRig) writeAsync(from, n int) <-chan writeResult {
	done := make(chan writeResult, 1)
	go func() {
		n, err := r.play.WriteFrames(buffer(from, n))
		done <- writeResult{n, err}
	}()
	return done
}

func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func mustPosition(t *testing.T, p *Playback[int16]) (int64, time.Duration) {
	t.Helper()
	frames, delay, err := p.Position()
	if err != nil {
		t.Fatalf("Position() error = %v", err)
	}
	return frames, delay
}

func framesDelay(n int) time.Duration { return time.Duration(n) * time.Second / 48000 }

var pausePaths = []struct {
	name     string
	fallback bool
}{
	{"hardware pause", false},
	{"drop and replay", true},
}

// Pausing with frames queued keeps every one of them, plays none twice, and
// causes no underrun, whichever way the PCM is stopped.
func TestPauseResume_PlaysEveryFrameOnceWithoutUnderrun(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 20, canPause: true, fallback: path.fallback})
			if n, err := rig.play.WriteFrames(buffer(0, 100)); n != 100 || err != nil {
				t.Fatalf("WriteFrames() = %d, %v", n, err)
			}
			rig.dev.advance(30)
			if pos, _ := mustPosition(t, rig.play); pos != 30 {
				t.Fatalf("Position() before pause = %d, want 30", pos)
			}

			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			state, queued, _ := rig.dev.snapshot()
			if path.fallback {
				// snd_pcm_drop then snd_pcm_prepare: PREPARED and empty.
				if state != fakePrepared || queued != 0 || rig.dev.dropCalls != 1 || rig.dev.pauseCalls != 0 {
					t.Fatalf("fallback pause left state %d, %d queued, %d drops, %d pauses", state, queued, rig.dev.dropCalls, rig.dev.pauseCalls)
				}
			} else if state != fakePaused || queued != 70 || rig.dev.dropCalls != 0 {
				t.Fatalf("hardware pause left state %d, %d queued, %d drops", state, queued, rig.dev.dropCalls)
			}

			// The hardware pointer cannot move while paused, so nothing underruns.
			rig.dev.advance(1000)
			if state, _, _ := rig.dev.snapshot(); state == fakeXRun {
				t.Fatal("PCM underran while paused")
			}
			pos, delay := mustPosition(t, rig.play)
			if pos != 30 || delay != framesDelay(70) {
				t.Fatalf("Position() while paused = %d, %v; want 30, %v", pos, delay, framesDelay(70))
			}

			if err := rig.play.Resume(); err != nil {
				t.Fatal(err)
			}
			if state, queued, _ := rig.dev.snapshot(); state != fakeRunning || queued != 70 {
				t.Fatalf("after resume: state %d with %d queued, want RUNNING with 70", state, queued)
			}
			if pos, _ := mustPosition(t, rig.play); pos != 30 {
				t.Fatalf("Position() after resume = %d, want 30", pos)
			}
			rig.dev.advance(70)
			_, _, played := rig.dev.snapshot()
			if !slices.Equal(played, interleaved(0, 100)) {
				t.Fatalf("device played %v, want frames 1 to 100 once each", played)
			}
			if pos, _ := mustPosition(t, rig.play); pos != 100 {
				t.Fatalf("Position() at the end = %d, want 100", pos)
			}
			if got := rig.pcm.xruns.Load(); got != 0 {
				t.Fatalf("%d underruns, want 0", got)
			}
		})
	}
}

// The replay copy holds at most one hardware buffer. Queued frames beyond it
// count as played, and Position still never goes back.
func TestPauseFallback_ReplaysOnlyTheFramesTheRingHolds(t *testing.T) {
	rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 20, ring: 40, canPause: false})
	if _, err := rig.play.WriteFrames(buffer(0, 100)); err != nil {
		t.Fatal(err)
	}
	rig.dev.advance(30)
	before, _ := mustPosition(t, rig.play)
	if err := rig.play.Pause(); err != nil {
		t.Fatal(err)
	}
	paused, _ := mustPosition(t, rig.play)
	if err := rig.play.Resume(); err != nil {
		t.Fatal(err)
	}
	after, _ := mustPosition(t, rig.play)
	rig.dev.advance(40)
	end, _ := mustPosition(t, rig.play)
	if before != 30 || paused != 60 || after != 60 || end != 100 {
		t.Fatalf("positions %d, %d, %d, %d; want 30, 60, 60, 100", before, paused, after, end)
	}
	want := slices.Concat(interleaved(0, 30), interleaved(60, 40))
	if _, _, played := rig.dev.snapshot(); !slices.Equal(played, want) {
		t.Fatalf("device played %v, want frames 1-30 then the newest 40", played)
	}
}

// A PCM that cannot pause, or whose snd_pcm_pause fails, falls back to drop.
func TestPause_FallsBackWhenTheHardwareCannotPause(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canPause bool
		pauseErr int32
	}{
		{"can_pause is false", false, 0},
		{"snd_pcm_pause fails", true, -int32(syscall.ENOSYS)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 100, threshold: 10, canPause: tc.canPause})
			rig.dev.pauseErr = tc.pauseErr
			if _, err := rig.play.WriteFrames(buffer(0, 50)); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Resume(); err != nil {
				t.Fatal(err)
			}
			rig.dev.advance(50)
			state, _, played := rig.dev.snapshot()
			if rig.dev.dropCalls != 1 || state == fakeXRun || !slices.Equal(played, interleaved(0, 50)) {
				t.Fatalf("drops %d, state %d, played %v", rig.dev.dropCalls, state, played)
			}
		})
	}
}

// Pause before the first write only marks the stream. Writes then wait for
// Resume, and Pause and Resume may repeat.
func TestPause_BeforeFirstWriteBlocksWritesUntilResume(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 100, threshold: 10, canPause: true, fallback: path.fallback})
			for range 2 {
				if err := rig.play.Pause(); err != nil {
					t.Fatal(err)
				}
			}
			if rig.dev.pauseCalls+rig.dev.dropCalls != 0 {
				t.Fatal("pausing an idle PCM called into the device")
			}
			done := rig.writeAsync(0, 20)
			within(t, rig.blocked, "WriteFrames to block")
			if _, queued, _ := rig.dev.snapshot(); queued != 0 {
				t.Fatalf("%d frames reached the device while paused", queued)
			}
			for range 2 {
				if err := rig.play.Resume(); err != nil {
					t.Fatal(err)
				}
			}
			if got := within(t, done, "WriteFrames"); got.n != 20 || got.err != nil {
				t.Fatalf("WriteFrames() = %d, %v after Resume", got.n, got.err)
			}
			if _, queued, _ := rig.dev.snapshot(); queued != 20 {
				t.Fatalf("%d frames queued, want 20", queued)
			}
		})
	}
}

// A Resume releases a write that pause blocked, and the frames play once.
func TestWriteFrames_BlockedByPauseContinuesAfterResume(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, canPause: true, fallback: path.fallback})
			if _, err := rig.play.WriteFrames(buffer(0, 30)); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			done := rig.writeAsync(30, 20)
			within(t, rig.blocked, "WriteFrames to block")
			if err := rig.play.Resume(); err != nil {
				t.Fatal(err)
			}
			if got := within(t, done, "WriteFrames"); got.n != 20 || got.err != nil {
				t.Fatalf("WriteFrames() = %d, %v", got.n, got.err)
			}
			rig.dev.advance(50)
			if _, _, played := rig.dev.snapshot(); !slices.Equal(played, interleaved(0, 50)) {
				t.Fatalf("device played %v, want frames 1 to 50", played)
			}
		})
	}
}

// Drop ends a pause and a write that it blocked fails with ErrDropped. The
// PCM is prepared and empty, and a later write is not affected.
func TestDrop_ReleasesWriteBlockedByPause(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, canPause: true, fallback: path.fallback})
			if _, err := rig.play.WriteFrames(buffer(0, 30)); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			done := rig.writeAsync(100, 20)
			within(t, rig.blocked, "WriteFrames to block")
			if err := rig.play.Drop(); err != nil {
				t.Fatal(err)
			}
			if got := within(t, done, "WriteFrames"); got.n != 0 || !errors.Is(got.err, ErrDropped) {
				t.Fatalf("WriteFrames() = %d, %v; want 0, ErrDropped", got.n, got.err)
			}
			if state, queued, _ := rig.dev.snapshot(); state != fakePrepared || queued != 0 {
				t.Fatalf("after Drop state %d with %d queued, want PREPARED and empty", state, queued)
			}
			if pos, _ := mustPosition(t, rig.play); pos != 0 {
				t.Fatalf("Position() after Drop = %d, want 0", pos)
			}

			// Drop ended the pause, so no Resume is needed.
			if n, err := rig.play.WriteFrames(buffer(200, 12)); n != 12 || err != nil {
				t.Fatalf("WriteFrames() after Drop = %d, %v", n, err)
			}
			rig.dev.advance(12)
			if _, _, played := rig.dev.snapshot(); !slices.Equal(played, interleaved(200, 12)) {
				t.Fatalf("device played %v, want only the frames written after Drop", played)
			}
		})
	}
}

// A write that waits for room in a full buffer ends with ErrDropped and the
// count it had written. It does not recover the wait as an underrun.
func TestDrop_ReleasesWriteBlockedOnFullBuffer(t *testing.T) {
	rig := newFakeRig(t, fakeConfig{capacity: 8, threshold: 4, canPause: true})
	done := rig.writeAsync(0, 20)
	within(t, rig.dev.inWait, "WriteFrames to wait for room")
	if err := rig.play.Drop(); err != nil {
		t.Fatal(err)
	}
	if got := within(t, done, "WriteFrames"); got.n != 8 || !errors.Is(got.err, ErrDropped) {
		t.Fatalf("WriteFrames() = %d, %v; want 8, ErrDropped", got.n, got.err)
	}
	if state, queued, _ := rig.dev.snapshot(); state != fakePrepared || queued != 0 {
		t.Fatalf("after Drop state %d with %d queued, want PREPARED and empty", state, queued)
	}
	if got := rig.pcm.xruns.Load(); got != 0 {
		t.Fatalf("%d underruns, want 0", got)
	}
}

// Drain waits while paused, finishes after Resume, and plays each user frame
// once followed by the padding. Drop ends it with ErrDropped.
func TestDrain_WhilePaused(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name+" resume", func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, tail: 4, canPause: true, fallback: path.fallback})
			if _, err := rig.play.WriteFrames(buffer(0, 50)); err != nil {
				t.Fatal(err)
			}
			rig.dev.advance(10)
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- rig.play.Drain() }()
			within(t, rig.blocked, "Drain to block")
			if err := rig.play.Resume(); err != nil {
				t.Fatal(err)
			}
			stop := make(chan struct{})
			defer close(stop)
			go rig.dev.finishDrains(stop)
			if err := within(t, done, "Drain"); err != nil {
				t.Fatalf("Drain() = %v", err)
			}
			want := slices.Concat(interleaved(0, 50), silenceFrames(4))
			if _, _, played := rig.dev.snapshot(); !slices.Equal(played, want) {
				t.Fatalf("device played %v, want 50 frames then 4 of padding", played)
			}
			if got := rig.pcm.xruns.Load(); got != 0 {
				t.Fatalf("%d underruns, want 0", got)
			}
		})
		t.Run(path.name+" drop", func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, tail: 4, canPause: true, fallback: path.fallback})
			if _, err := rig.play.WriteFrames(buffer(0, 50)); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- rig.play.Drain() }()
			within(t, rig.blocked, "Drain to block")
			if err := rig.play.Drop(); err != nil {
				t.Fatal(err)
			}
			if err := within(t, done, "Drain"); !errors.Is(err, ErrDropped) {
				t.Fatalf("Drain() = %v, want ErrDropped", err)
			}
		})
	}
}

// Position counts user frames only. The padding that Drain queues is not
// counted while it plays, and the position never goes back across the drain.
func TestPosition_ExcludesDrainPaddingAndStaysMonotonic(t *testing.T) {
	rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, tail: 10, canPause: true})
	if _, err := rig.play.WriteFrames(buffer(0, 50)); err != nil {
		t.Fatal(err)
	}
	rig.dev.advance(20)
	last := int64(0)
	check := func(want int64, when string) {
		t.Helper()
		pos, _ := mustPosition(t, rig.play)
		if pos != want || pos < last {
			t.Fatalf("Position() %s = %d (previous %d), want %d", when, pos, last, want)
		}
		last = pos
	}
	check(20, "before Drain")

	done := make(chan error, 1)
	go func() { done <- rig.play.Drain() }()
	within(t, rig.dev.drainStarted, "Drain to start draining")
	// 30 user frames and 10 padding frames are queued.
	check(20, "with the padding queued")
	rig.dev.advance(35)
	check(50, "with only padding left")
	rig.dev.advance(5)
	if err := within(t, done, "Drain"); err != nil {
		t.Fatalf("Drain() = %v", err)
	}
	check(50, "after Drain")
	if _, delay := mustPosition(t, rig.play); delay != 0 {
		t.Fatalf("delay after Drain = %v, want 0", delay)
	}
	if err := rig.play.Drop(); err != nil {
		t.Fatal(err)
	}
	if pos, _ := mustPosition(t, rig.play); pos != 0 {
		t.Fatalf("Position() after Drop = %d, want 0", pos)
	}
}

// Pausing a drain by dropping its queue discards the padding too. After Resume
// the padding is queued again and the position stays where it was.
func TestPauseFallback_DuringDrainQueuesThePaddingAgain(t *testing.T) {
	rig := newFakeRig(t, fakeConfig{capacity: 200, threshold: 10, tail: 10, canPause: true})
	if _, err := rig.play.WriteFrames(buffer(0, 50)); err != nil {
		t.Fatal(err)
	}
	rig.dev.advance(20)
	done := make(chan error, 1)
	go func() { done <- rig.play.Drain() }()
	within(t, rig.dev.drainStarted, "Drain to start draining")

	// DRAINING is not RUNNING, so this pause drops and replays.
	if err := rig.play.Pause(); err != nil {
		t.Fatal(err)
	}
	within(t, rig.blocked, "Drain to block")
	if rig.dev.dropCalls != 1 {
		t.Fatalf("%d drops, want 1", rig.dev.dropCalls)
	}
	if pos, _ := mustPosition(t, rig.play); pos != 20 {
		t.Fatalf("Position() while paused = %d, want 20", pos)
	}
	if err := rig.play.Resume(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	go rig.dev.finishDrains(stop)
	if err := within(t, done, "Drain"); err != nil {
		t.Fatalf("Drain() = %v", err)
	}
	want := slices.Concat(interleaved(0, 50), silenceFrames(10))
	if _, _, played := rig.dev.snapshot(); !slices.Equal(played, want) {
		t.Fatalf("device played %v, want 50 frames then 10 of padding", played)
	}
	if pos, _ := mustPosition(t, rig.play); pos != 50 {
		t.Fatalf("Position() after Drain = %d, want 50", pos)
	}
}

// Close wakes a write that pause blocked. Afterward every control returns
// os.ErrClosed.
func TestClose_WakesWriteBlockedByPause(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := newFakeRig(t, fakeConfig{capacity: 100, threshold: 10, canPause: true, fallback: path.fallback})
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			done := rig.writeAsync(0, 10)
			within(t, rig.blocked, "WriteFrames to block")
			if err := rig.play.Close(); err != nil {
				t.Fatal(err)
			}
			if got := within(t, done, "WriteFrames"); got.n != 0 || got.err == nil {
				t.Fatalf("WriteFrames() = %d, %v; want 0 and an error", got.n, got.err)
			}
			for name, err := range map[string]error{
				"Pause":  rig.play.Pause(),
				"Resume": rig.play.Resume(),
				"Drop":   rig.play.Drop(),
				"Drain":  rig.play.Drain(),
			} {
				if !errors.Is(err, os.ErrClosed) {
					t.Errorf("%s() after Close = %v, want os.ErrClosed", name, err)
				}
			}
			if _, _, err := rig.play.Position(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("Position() after Close = %v, want os.ErrClosed", err)
			}
			if err := rig.play.Close(); err != nil {
				t.Errorf("second Close() = %v", err)
			}
		})
	}
}

// Pausing a PCM that already underran prepares it and counts the underrun.
// Position reports everything as played, with no delay.
func TestPause_AfterUnderrunPreparesAndCountsIt(t *testing.T) {
	rig := newFakeRig(t, fakeConfig{capacity: 100, threshold: 10, canPause: true})
	if _, err := rig.play.WriteFrames(buffer(0, 20)); err != nil {
		t.Fatal(err)
	}
	rig.dev.advance(30) // past the queue: XRUN
	if state, _, _ := rig.dev.snapshot(); state != fakeXRun {
		t.Fatalf("state %d, want XRUN", state)
	}
	if pos, delay := mustPosition(t, rig.play); pos != 20 || delay != 0 {
		t.Fatalf("Position() in XRUN = %d, %v; want 20, 0", pos, delay)
	}
	if err := rig.play.Pause(); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := rig.dev.snapshot(); state != fakePrepared || rig.pcm.xruns.Load() != 1 {
		t.Fatalf("state %d, %d underruns; want PREPARED and 1", state, rig.pcm.xruns.Load())
	}
	if err := rig.play.Resume(); err != nil {
		t.Fatal(err)
	}
}

func TestFrameRing_KeepsTheNewestFramesAcrossWraparound(t *testing.T) {
	ring := newFrameRing(4, 2)
	ring.write([]byte{1, 1, 2, 2, 3, 3})
	ring.write([]byte{4, 4, 5, 5}) // wraps and evicts frame 1
	if got := ring.last(3); !slices.Equal(got, []byte{3, 3, 4, 4, 5, 5}) {
		t.Fatalf("last(3) = %v", got)
	}
	ring.write([]byte{6, 6, 7, 7, 8, 8, 9, 9, 10, 10}) // longer than the ring
	if got := ring.last(9); ring.frames() != 4 || !slices.Equal(got, []byte{7, 7, 8, 8, 9, 9, 10, 10}) {
		t.Fatalf("last(9) = %v with %d frames", got, ring.frames())
	}
	ring.reset()
	if ring.frames() != 0 || len(ring.last(2)) != 0 {
		t.Fatal("ring not empty after reset")
	}
}
