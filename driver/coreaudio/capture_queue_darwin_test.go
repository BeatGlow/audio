//go:build !ios

package coreaudio

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

// ramp returns interleaved stereo frames whose left sample is the frame
// number and whose right sample is its negation.
func ramp(from, frames int) []int16 {
	out := make([]int16, 0, 2*frames)
	for i := from; i < from+frames; i++ {
		out = append(out, int16(i), int16(-i))
	}
	return out
}

func TestFrameQueue_DropsOldestAndCounts(t *testing.T) {
	q := newFrameQueue[int16](2, 4)
	q.push(ramp(0, 3))
	q.push(ramp(3, 3)) // Holds 6 frames in 4: frames 0 and 1 are dropped.
	if got := q.droppedFrames(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
	dst := audio.NewBuffer[int16](2, 8)
	n, err := q.pop(dst)
	if err != nil || n != 4 {
		t.Fatalf("pop = %d, %v, want 4, nil", n, err)
	}
	if want := []int16{2, 3, 4, 5}; !slices.Equal(dst[0][:n], want) {
		t.Fatalf("left = %v, want %v (newest frames)", dst[0][:n], want)
	}
	if want := []int16{-2, -3, -4, -5}; !slices.Equal(dst[1][:n], want) {
		t.Fatalf("right = %v, want %v", dst[1][:n], want)
	}
}

func TestFrameQueue_PushLargerThanCapacityKeepsNewest(t *testing.T) {
	q := newFrameQueue[int16](2, 3)
	q.push(ramp(0, 2))
	q.push(ramp(10, 5)) // 2 queued frames and 2 of the new ones are dropped.
	if got := q.droppedFrames(); got != 4 {
		t.Fatalf("dropped = %d, want 4", got)
	}
	dst := audio.NewBuffer[int16](2, 8)
	n, _ := q.pop(dst)
	if want := []int16{12, 13, 14}; n != 3 || !slices.Equal(dst[0][:n], want) {
		t.Fatalf("left = %v, want %v", dst[0][:n], want)
	}
}

func TestFrameQueue_WrapsAroundWithoutLoss(t *testing.T) {
	q := newFrameQueue[int16](2, 5)
	dst := audio.NewBuffer[int16](2, 3)
	next := 0
	for round := range 10 {
		q.push(ramp(round*3, 3))
		n, _ := q.pop(dst)
		for i := range n {
			if int(dst[0][i]) != next {
				t.Fatalf("round %d: got frame %d, want %d", round, dst[0][i], next)
			}
			next++
		}
	}
	if q.droppedFrames() != 0 {
		t.Fatalf("dropped = %d with a reader keeping up", q.droppedFrames())
	}
}

func TestFrameQueue_ReadBlocksUntilPush(t *testing.T) {
	q := newFrameQueue[int16](2, 4)
	got := make(chan int, 1)
	go func() {
		n, _ := q.read(t.Context(), audio.NewBuffer[int16](2, 4))
		got <- n
	}()
	select {
	case n := <-got:
		t.Fatalf("read returned %d frames from an empty queue", n)
	case <-time.After(30 * time.Millisecond):
	}
	q.push(ramp(0, 2))
	select {
	case n := <-got:
		if n != 2 {
			t.Fatalf("read = %d frames, want 2", n)
		}
	case <-time.After(time.Second):
		t.Fatal("read did not wake on push")
	}
}

func TestFrameQueue_CancelAndCloseWakeRead(t *testing.T) {
	q := newFrameQueue[int16](2, 4)
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stop")
	errs := make(chan error, 1)
	go func() {
		_, err := q.read(ctx, audio.NewBuffer[int16](2, 4))
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel(cause)
	select {
	case err := <-errs:
		if !errors.Is(err, cause) {
			t.Fatalf("canceled read = %v, want %v", err, cause)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("cancel did not release the read")
	}

	go func() {
		_, err := q.read(t.Context(), audio.NewBuffer[int16](2, 4))
		errs <- err
	}()
	time.Sleep(20 * time.Millisecond)
	q.close(nil)
	select {
	case err := <-errs:
		if err != io.EOF {
			t.Fatalf("closed read = %v, want io.EOF", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("close did not release the read")
	}
}

func TestBufferListChannels(t *testing.T) {
	// AudioBufferList with two buffers of 1 and 2 channels.
	raw := make([]byte, 8+2*16)
	raw[0] = 2
	raw[8] = 1
	raw[8+16] = 2
	if got := bufferListChannels(raw); got != 3 {
		t.Fatalf("channels = %d, want 3", got)
	}
	if got := bufferListChannels(raw[:6]); got != 0 {
		t.Fatalf("truncated list = %d, want 0", got)
	}
}
