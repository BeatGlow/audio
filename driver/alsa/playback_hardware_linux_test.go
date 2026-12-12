//go:build linux && (amd64 || arm64)

package alsa

import (
	"errors"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

// These tests need a real PCM. Set BEATGLOW_ALSA_DEVICE to its name, such as
// hw:Loopback,0,7 for snd-aloop or "pipewire". Set BEATGLOW_ALSA_SILENT=1 to
// write silence instead of a quiet 440 Hz sine, for a PCM that reaches speakers
// or a shared player. The tests measure Position against the frames written and
// the delay that snd_pcm_delay reports, which hold for silence too.

const hardwareRate = 48000

type hardwareRig struct {
	play *Playback[int16]
	pcm  *alsaPlaybackPCM
	// block is the number of frames per WriteFrames call.
	block   int
	period  int
	written atomic.Int64 // frames accepted by finished WriteFrames calls
	amp     float64
	phase   float64
	mu      sync.Mutex // guards phase
}

func openHardware(t *testing.T, fallback bool) *hardwareRig {
	t.Helper()
	device := os.Getenv("BEATGLOW_ALSA_DEVICE")
	if device == "" {
		t.Skip("BEATGLOW_ALSA_DEVICE does not name a PCM")
	}
	play, err := OpenPlayback[int16](t.Context(), PlaybackConfig{Device: device, RateHz: hardwareRate, Channels: 2})
	if err != nil {
		t.Skipf("cannot open %q: %v", device, err)
	}
	t.Cleanup(func() { _ = play.Close() })
	pcm := play.pcm.(*alsaPlaybackPCM)
	pcm.forceFallback = fallback
	rig := &hardwareRig{play: play, pcm: pcm, period: play.PreferredBlockFrames(), amp: 0.1 * math.MaxInt16}
	rig.block = max(1, rig.period/4)
	if os.Getenv("BEATGLOW_ALSA_SILENT") == "1" {
		rig.amp = 0
	}
	t.Logf("device %q: rate %d Hz, period %d frames, buffer %d frames, can_pause %v, forced fallback %v",
		device, play.PCMFormat().RateHz, rig.period, pcm.bufferFrames, pcm.canPause, fallback)
	return rig
}

// write plays n frames of sine in blocks and counts the accepted frames.
func (r *hardwareRig) write(n int) error {
	for n > 0 {
		frames := min(n, r.block)
		left, right := make([]int16, frames), make([]int16, frames)
		r.mu.Lock()
		for i := range frames {
			v := int16(r.amp * math.Sin(r.phase))
			left[i], right[i] = v, v
			r.phase += 2 * math.Pi * 440 / hardwareRate
		}
		r.mu.Unlock()
		got, err := r.play.WriteFrames(audio.Buffer[int16]{left, right})
		r.written.Add(int64(got))
		if err != nil {
			return err
		}
		n -= frames
	}
	return nil
}

// stream writes until stop closes and keeps going after a Drop.
func (r *hardwareRig) stream(stop <-chan struct{}) <-chan error {
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := r.write(r.block); err != nil && !errors.Is(err, ErrDropped) {
				done <- err
				return
			}
		}
	}()
	return done
}

// Pausing in the middle of playback must not underrun, on the hardware path
// and on the drop and replay path.
func TestHardwarePauseResume_CausesNoUnderrun(t *testing.T) {
	for _, path := range pausePaths {
		t.Run(path.name, func(t *testing.T) {
			rig := openHardware(t, path.fallback)
			if !path.fallback && !rig.pcm.canPause {
				t.Skip("the device cannot pause in hardware")
			}
			if err := rig.write(hardwareRate); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Pause(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(500 * time.Millisecond)
			if err := rig.play.Resume(); err != nil {
				t.Fatal(err)
			}
			if err := rig.write(hardwareRate); err != nil {
				t.Fatal(err)
			}
			if err := rig.play.Drain(); err != nil {
				t.Fatal(err)
			}
			frames, _, err := rig.play.Position()
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("played %d of %d frames, %d underruns", frames, rig.written.Load(), rig.pcm.xruns.Load())
			if got := rig.pcm.xruns.Load(); got != 0 {
				t.Fatalf("%d underruns, want 0", got)
			}
		})
	}
}

// After Drop, playback of the next frames must start within two periods and a
// scheduling allowance. A sound server adds latency past the ALSA buffer,
// which snd_pcm_delay includes; the limit allows for that part.
func TestHardwareDrop_RestartsWithinTwoPeriods(t *testing.T) {
	rig := openHardware(t, false)
	stop := make(chan struct{})
	done := rig.stream(stop)
	time.Sleep(300 * time.Millisecond)
	_, steady, err := rig.play.Position()
	if err != nil {
		t.Fatal(err)
	}
	beyond := max(0, steady-time.Duration(rig.pcm.bufferFrames)*time.Second/hardwareRate)
	if err := rig.play.Drop(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var elapsed time.Duration
	for {
		frames, _, err := rig.play.Position()
		if err != nil {
			t.Fatal(err)
		}
		if frames > 0 {
			elapsed = time.Since(start)
			break
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("Position() stayed 0 for 2 s after Drop")
		}
		time.Sleep(time.Millisecond)
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	limit := 2*time.Duration(rig.period)*time.Second/hardwareRate + 20*time.Millisecond + beyond
	t.Logf("Position() first exceeded 0 %v after Drop returned; limit %v, including %v of latency past the buffer",
		elapsed, limit, beyond)
	if elapsed > limit {
		t.Fatalf("playback restarted after %v, want at most %v", elapsed, limit)
	}
}

// Position must never go back, and must follow the frames written minus the
// delay that the device reports.
func TestHardwarePosition_TracksWrittenFramesMinusDelay(t *testing.T) {
	rig := openHardware(t, false)
	stop := make(chan struct{})
	done := rig.stream(stop)

	var last, first int64
	var firstAt time.Time
	var maxWall, maxModel float64
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	end := time.After(2 * time.Second)
sampling:
	for {
		select {
		case <-end:
			break sampling
		case <-tick.C:
		}
		before := rig.written.Load()
		frames, delay, err := rig.play.Position()
		after := rig.written.Load()
		if err != nil {
			t.Fatal(err)
		}
		if frames < last {
			t.Fatalf("Position() went back from %d to %d", last, frames)
		}
		last = frames

		// The device holds the frames of a write that is still running, and
		// the counter does not yet, so allow one block for the window.
		delayFrames := int64(math.Round(delay.Seconds() * hardwareRate))
		// Position is never below 0, also while the delay exceeds the frames
		// written, as it does at the start on a sound server.
		lowest := max(0, before-delayFrames-int64(rig.period))
		highest := max(0, after+int64(rig.block)-delayFrames+int64(rig.period))
		if frames < lowest || frames > highest {
			t.Fatalf("Position() = %d with delay %d frames and %d to %d written; want %d to %d",
				frames, delayFrames, before, after, lowest, highest)
		}
		model := float64(frames - max(0, after-delayFrames))
		maxModel = math.Max(maxModel, math.Abs(model))

		if frames > 0 && first == 0 {
			first, firstAt = frames, time.Now()
		}
		if first > 0 {
			want := time.Since(firstAt).Seconds() * hardwareRate
			maxWall = math.Max(maxWall, math.Abs(float64(frames-first)-want))
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Logf("period %d frames; largest gap to written minus delay %.0f frames; largest wall-clock deviation %.0f frames",
		rig.period, maxModel, maxWall)
}
