//go:build !ios

package coreaudio_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/coreaudio"
)

func TestOpenPlayback_RejectsEncodingAndLayoutThatNeedConversion(t *testing.T) {
	for _, test := range []struct {
		name     string
		layout   audio.Layout
		encoding audio.Encoding
	}{
		{
			"signed encoding for float32 playback",
			audio.Layout{audio.Mono},
			audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 32,
			},
		},
		{
			"reversed stereo",
			audio.Layout{
				audio.FrontRight,
				audio.FrontLeft,
			},
			audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, err := coreaudio.OpenPlayback[float32](t.Context(), audio.Format{
				RateHz:   48000,
				Layout:   test.layout,
				Encoding: test.encoding,
			}, coreaudio.PlaybackOptions{})
			if p != nil || !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("incompatible playback opened: playback %v, error %v", p, err)
			}
		})
	}
}

func TestIdlePlaybackReportsFormatAndReleasesQueueOnClose(t *testing.T) {
	format := audio.Format{
		RateHz: 44100,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	p, err := coreaudio.OpenPlayback[float32](
		t.Context(),
		format,
		coreaudio.PlaybackOptions{
			BlockFrames:  64,
			QueueBuffers: 2,
		},
	)
	if err != nil {
		var status *coreaudio.StatusError
		if errors.As(err, &status) && status.Status == -66680 { // kAudioQueueErr_InvalidDevice
			t.Skipf("no default CoreAudio device: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("close AudioQueue: %v", err)
		}
	})
	got := p.PCMFormat()
	if !got.Equal(format) {
		t.Fatalf("queue input format = %+v, want %+v", got, format)
	}
	if got := p.PreferredBlockFrames(); got != 64 {
		t.Fatalf("preferred block frames = %d, want 64", got)
	}
	if n, err := p.WriteFrames(audio.Buffer[float32]{{1}, nil}); n != 0 || !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("uneven planes wrote %d frames, error %v", n, err)
	}
	if err := p.Drain(); err != nil {
		t.Fatalf("drain idle playback: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("close idle playback: %v", err)
	}
	if n, err := p.WriteFrames(audio.Buffer[float32]{{1}, {1}}); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed sink wrote %d frames, error %v", n, err)
	}
}

func TestOpenPlaybackRejectsNilContextBeforeOpeningDevice(t *testing.T) {
	var ctx context.Context
	if p, err := coreaudio.OpenPlayback[float32](ctx, audio.Format{}, coreaudio.PlaybackOptions{}); p != nil ||
		!errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context CoreAudio playback returned %v, %v", p, err)
	}
}

func TestOpenPlayback_RejectsIntegerDepthsTheSampleTypeCannotCarry(t *testing.T) {
	format := func(bits int) audio.Format {
		return audio.Format{
			RateHz:   48000,
			Layout:   audio.Layout{audio.Mono},
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
		}
	}
	for _, tc := range []struct {
		name string
		open func() (any, error)
	}{
		{"12-bit int16", func() (any, error) {
			return coreaudio.OpenPlayback[int16](t.Context(), format(12), coreaudio.PlaybackOptions{})
		}},
		{"20-bit int32", func() (any, error) {
			return coreaudio.OpenPlayback[int32](t.Context(), format(20), coreaudio.PlaybackOptions{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := tc.open()
			if !errors.Is(err, audio.ErrFormat) {
				t.Fatalf("got %v, %v; want audio.ErrFormat", p, err)
			}
		})
	}
}

const transportRate = 44100

// openTransport opens a mono float playback at 44.1 kHz on the default output
// and skips the test when the machine has no output device. The tests play
// silence, so they are inaudible.
func openTransport(t *testing.T, block, buffers int) *coreaudio.Playback[float32] {
	t.Helper()
	p, err := coreaudio.OpenPlayback[float32](t.Context(), audio.Format{
		RateHz:   transportRate,
		Layout:   audio.Layout{audio.Mono},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, coreaudio.PlaybackOptions{BlockFrames: block, QueueBuffers: buffers})
	if err != nil {
		var status *coreaudio.StatusError
		if errors.As(err, &status) && status.Status == -66680 { // kAudioQueueErr_InvalidDevice
			t.Skipf("no default CoreAudio device: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func silence(frames int) audio.Buffer[float32] { return audio.Buffer[float32]{make([]float32, frames)} }

type writeResult struct {
	n   int
	err error
}

// writeAsync starts WriteFrames in a goroutine.
func writeAsync(p *coreaudio.Playback[float32], frames int) <-chan writeResult {
	result := make(chan writeResult, 1)
	go func() {
		n, err := p.WriteFrames(silence(frames))
		result <- writeResult{n, err}
	}()
	return result
}

// expectBlocked fails when the write returned within d.
func expectBlocked(t *testing.T, result <-chan writeResult, d time.Duration) {
	t.Helper()
	select {
	case got := <-result:
		t.Fatalf("write returned early with %d frames, error %v", got.n, got.err)
	case <-time.After(d):
	}
}

func awaitWrite(t *testing.T, result <-chan writeResult) writeResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("write did not return")
		return writeResult{}
	}
}

func position(t *testing.T, p *coreaudio.Playback[float32]) (int64, time.Duration) {
	t.Helper()
	frames, delay, err := p.Position()
	if err != nil {
		t.Fatal(err)
	}
	return frames, delay
}

// AudioQueuePause keeps queued buffers and AudioQueueStart resumes a paused
// queue (AudioToolbox, AudioQueue.h). Drain then plays everything written.
func TestPlaybackPauseResumeKeepsFrames(t *testing.T) {
	const block = 1102 // 25 ms
	p := openTransport(t, block, 2)
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := p.Pause(); err != nil {
		t.Fatalf("second Pause: %v", err)
	}
	if err := p.Resume(); err != nil { // Resume before any start only clears the flag.
		t.Fatal(err)
	}
	if err := p.Resume(); err != nil {
		t.Fatalf("second Resume: %v", err)
	}
	if n, err := p.WriteFrames(silence(2 * block)); n != 2*block || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	time.Sleep(30 * time.Millisecond)
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := p.Drain(); err != nil {
		t.Fatalf("drain: %v", err)
	}
	// With the queue stopped, every written frame has been heard.
	if frames, delay := position(t, p); frames != 2*block || delay != 0 {
		t.Fatalf("position after drain = %d frames, delay %v; want %d, 0", frames, delay, 2*block)
	}
}

func TestPlaybackWriteBlockedByPause(t *testing.T) {
	const block = 441
	for _, test := range []struct {
		name    string
		end     func(*coreaudio.Playback[float32]) error
		wantN   int
		wantErr error
	}{
		{"Drop", (*coreaudio.Playback[float32]).Drop, 0, coreaudio.ErrDropped},
		{"Resume", (*coreaudio.Playback[float32]).Resume, 3 * block, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := openTransport(t, block, 4)
			// Pause before the first write is allowed and must not start the queue.
			if err := p.Pause(); err != nil {
				t.Fatal(err)
			}
			result := writeAsync(p, 3*block)
			expectBlocked(t, result, 100*time.Millisecond)
			// Pause and Position work while the write is blocked.
			if frames, delay := position(t, p); frames != 0 || delay != 0 {
				t.Fatalf("blocked write enqueued frames: position %d, delay %v", frames, delay)
			}
			if err := test.end(p); err != nil {
				t.Fatal(err)
			}
			got := awaitWrite(t, result)
			if got.n != test.wantN || !errors.Is(got.err, test.wantErr) {
				t.Fatalf("write = %d, %v; want %d, %v", got.n, got.err, test.wantN, test.wantErr)
			}
		})
	}
}

func TestPlaybackCloseWakesWriteBlockedByPause(t *testing.T) {
	p := openTransport(t, 441, 4)
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	result := writeAsync(p, 441)
	expectBlocked(t, result, 50*time.Millisecond)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if got := awaitWrite(t, result); got.n != 0 || !errors.Is(got.err, os.ErrClosed) {
		t.Fatalf("write = %d, %v; want 0, os.ErrClosed", got.n, got.err)
	}
	if err := p.Pause(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Pause after Close = %v", err)
	}
}

func TestPlaybackDropEndsWriteWaitingForFreeBuffer(t *testing.T) {
	const block = 4410 // 100 ms
	p := openTransport(t, block, 2)
	result := writeAsync(p, 6*block) // The third block waits for the first to play.
	expectBlocked(t, result, 50*time.Millisecond)
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	got := awaitWrite(t, result)
	if !errors.Is(got.err, coreaudio.ErrDropped) || got.n%block != 0 || got.n >= 6*block {
		t.Fatalf("write = %d, %v; want a whole number of blocks and ErrDropped", got.n, got.err)
	}
	if frames, delay := position(t, p); frames != 0 || delay != 0 {
		t.Fatalf("position after Drop = %d, %v", frames, delay)
	}
	// A write that starts after Drop is unaffected and uses the returned buffers.
	if n, err := p.WriteFrames(silence(3 * block)); n != 3*block || err != nil {
		t.Fatalf("write after Drop = %d, %v", n, err)
	}
}

func TestPlaybackPositionAdvancesAtTheSampleRate(t *testing.T) {
	const block = 4410
	p := openTransport(t, block, 4)
	feeder := writeAsync(p, 10*block) // One second of silence.
	deadline := time.Now().Add(2 * time.Second)
	var start, previous int64
	var began time.Time
	for {
		frames, _ := position(t, p)
		if frames < previous {
			t.Fatalf("position went back from %d to %d", previous, frames)
		}
		previous = frames
		if began.IsZero() && frames > 0 {
			start, began = frames, time.Now()
		}
		if !began.IsZero() && time.Since(began) >= 500*time.Millisecond {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("position never advanced")
		}
		time.Sleep(5 * time.Millisecond)
	}
	elapsed := time.Since(began).Seconds()
	got := float64(previous-start) / elapsed
	if want := float64(transportRate); got < want-block/elapsed || got > want+block/elapsed {
		t.Fatalf("position advanced %d frames in %.3f s (%.0f frames/s), want %d within one block",
			previous-start, elapsed, got, transportRate)
	}
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	if got := awaitWrite(t, feeder); !errors.Is(got.err, coreaudio.ErrDropped) {
		t.Fatalf("feeder = %d, %v; want ErrDropped", got.n, got.err)
	}
	if frames, delay := position(t, p); frames != 0 || delay != 0 {
		t.Fatalf("position after Drop = %d, %v; want 0, 0", frames, delay)
	}
}

// AudioQueuePause freezes the queue's sample time (AudioQueueGetCurrentTime),
// so Position stays fixed while paused and moves again after Resume.
func TestPlaybackPositionFrozenWhilePaused(t *testing.T) {
	const block = 4410
	p := openTransport(t, block, 4)
	feeder := writeAsync(p, 8*block)
	for frames, _ := position(t, p); frames == 0; frames, _ = position(t, p) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	frozen, _ := position(t, p)
	for range 5 {
		time.Sleep(20 * time.Millisecond)
		if frames, _ := position(t, p); frames != frozen {
			t.Fatalf("position moved while paused: %d, then %d", frozen, frames)
		}
	}
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for frames, _ := position(t, p); frames <= frozen; frames, _ = position(t, p) {
		if time.Now().After(deadline) {
			t.Fatalf("position stayed at %d after Resume", frames)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	awaitWrite(t, feeder)
}
