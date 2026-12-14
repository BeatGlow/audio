package alsa

import (
	"testing"
	"time"
)

// playbackSizes sizes the period and buffer at the rate the device opened,
// so their durations hold when it differs from the request: a plug over a
// Loopback fixed at 192 kHz opens 192 kHz for a 44.1 kHz request.
func TestPlaybackSizesAtOpenedRate(t *testing.T) {
	for _, c := range []struct {
		rate           uint32
		period, buffer time.Duration
		wantPeriod     uint
		wantBuffer     uint
	}{
		{192000, DefaultPeriodTime, DefaultBufferTime, 1920, 19200},
		{44100, DefaultPeriodTime, DefaultBufferTime, 441, 4410},
		{48000, 5 * time.Millisecond, 200 * time.Millisecond, 240, 9600},
		// The buffer holds at least two periods, and a period one frame.
		{48000, 20 * time.Millisecond, 10 * time.Millisecond, 960, 1920},
		{8000, time.Microsecond, time.Microsecond, 1, 2},
	} {
		period, buffer := playbackSizes(c.rate, c.period, c.buffer)
		if period != c.wantPeriod || buffer != c.wantBuffer {
			t.Errorf("rate %d, %v/%v: period %d, buffer %d; want %d, %d",
				c.rate, c.period, c.buffer, period, buffer, c.wantPeriod, c.wantBuffer)
		}
		got := time.Duration(buffer) * time.Second / time.Duration(c.rate)
		if c.buffer >= 2*c.period && got != c.buffer {
			t.Errorf("rate %d: buffer lasts %v, want %v", c.rate, got, c.buffer)
		}
	}
}
