//go:build !ios

package coreaudio_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/coreaudio"
)

// openTestCapture opens the default input at 48 kHz mono and skips when the
// host has no input, refuses the open, or delivers no audio, which is what
// macOS does when microphone permission is missing.
func openTestCapture(t *testing.T) *coreaudio.Capture[float32] {
	t.Helper()
	devices, err := coreaudio.CaptureDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) == 0 {
		t.Skip("no CoreAudio input device")
	}
	c, err := coreaudio.OpenCapture[float32](t.Context(), coreaudio.CaptureOptions{
		Format: audio.Format{RateHz: 48000, Layout: audio.MonoLayout},
	})
	if err != nil {
		t.Skipf("cannot open the default input: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := c.ReadFramesContext(ctx, audio.NewBuffer[float32](1, 480)); errors.Is(err, context.DeadlineExceeded) {
		t.Skip("input delivered no audio in 3 s; microphone permission is probably denied")
	} else if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCaptureDevices_MarksOneDefault(t *testing.T) {
	devices, err := coreaudio.CaptureDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) == 0 {
		t.Skip("no CoreAudio input device")
	}
	defaults := 0
	for _, d := range devices {
		if d.UID == "" {
			t.Errorf("device %q has no UID", d.Name)
		}
		if d.Default {
			defaults++
		}
	}
	if defaults > 1 {
		t.Fatalf("%d default inputs in %+v", defaults, devices)
	}
}

func TestOpenCaptureDevice_RejectsUnknownUIDAndBadFormat(t *testing.T) {
	if _, err := coreaudio.OpenCaptureDevice[float32](t.Context(), "no such device", coreaudio.CaptureOptions{}); err == nil {
		t.Fatal("unknown UID opened")
	}
	_, err := coreaudio.OpenCapture[float32](t.Context(), coreaudio.CaptureOptions{
		Format: audio.Format{RateHz: 48000, Layout: audio.Layout{audio.FrontRight, audio.FrontLeft}},
	})
	if !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("reversed stereo: %v, want ErrFormat", err)
	}
}

func TestCapture_ReadsFramesAtRequestedRate(t *testing.T) {
	c := openTestCapture(t)
	format := c.PCMFormat()
	if format.RateHz != 48000 || len(format.Layout) != 1 {
		t.Fatalf("format = %+v, want 48000 Hz mono", format)
	}
	dst := audio.NewBuffer[float32](1, 960)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	total := 0
	for total < 960 {
		n, err := c.ReadFramesContext(ctx, dst)
		if err != nil {
			t.Fatalf("after %d frames: %v", total, err)
		}
		total += n
	}
}

func TestCapture_CancelReleasesBlockedRead(t *testing.T) {
	c := openTestCapture(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stop reading")
	result := make(chan error, 1)
	go func() {
		dst := audio.NewBuffer[float32](1, 480)
		for {
			if _, err := c.ReadFramesContext(ctx, dst); err != nil {
				result <- err
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel(cause)
	select {
	case err := <-result:
		if !errors.Is(err, cause) {
			t.Fatalf("read = %v, want %v", err, cause)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Fatalf("cancel took %v", d)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not release the read")
	}
}

func TestCapture_CloseWakesReadWithEOF(t *testing.T) {
	c := openTestCapture(t)
	result := make(chan error, 1)
	go func() {
		dst := audio.NewBuffer[float32](1, 480)
		for {
			if _, err := c.ReadFrames(dst); err != nil {
				result <- err
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-result:
		if err != io.EOF {
			t.Fatalf("read after Close = %v, want io.EOF", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not wake the read")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestCapture_DropsWhenReaderIdle(t *testing.T) {
	c := openTestCapture(t)
	time.Sleep(500 * time.Millisecond) // Far more than the 150 ms queue.
	if c.Dropped() == 0 {
		t.Fatal("no frames dropped while nobody read")
	}
}
