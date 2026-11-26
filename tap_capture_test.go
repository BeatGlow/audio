package audio

import (
	"context"
	"errors"
	"testing"
	"time"
)

type tapReadRequest struct {
	samples []int32
	reply   chan tapReadResponse
}

type tapReadResponse struct {
	frames int
	err    error
}

// manualTapPCM lets the test suspend the capture stream between native reads.
type manualTapPCM struct {
	requests chan tapReadRequest
	closed   chan struct{}
}

func (p *manualTapPCM) readFrames(ctx context.Context, dst []int32) (int, error) {
	req := tapReadRequest{samples: dst, reply: make(chan tapReadResponse, 1)}
	select {
	case p.requests <- req:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	select {
	case response := <-req.reply:
		return response.frames, response.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (p *manualTapPCM) close() error {
	close(p.closed)
	return nil
}

func newManualTap(t *testing.T) (*tapCapture, *manualTapPCM, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	pcm := &manualTapPCM{requests: make(chan tapReadRequest), closed: make(chan struct{})}
	tap, err := startTap(ctx, func() (tapPCM, error) { return pcm, nil })
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = tap.Close()
	})
	return tap, pcm, cancel
}

func nextTapRead(t *testing.T, pcm *manualTapPCM) tapReadRequest {
	t.Helper()
	select {
	case req := <-pcm.requests:
		return req
	case <-time.After(time.Second):
		t.Fatal("capture stalled waiting for visualization to consume stale data")
		return tapReadRequest{}
	}
}

func TestTapReaderKeepsASplitStereoBlockContiguous(t *testing.T) {
	tap, pcm, _ := newManualTap(t)

	first := nextTapRead(t, pcm)
	first.reply <- tapReadResponse{frames: TapBlockFrames}
	if block := <-tap.Blocks(); block.Sequence != 1 {
		t.Fatalf("received block %d before the split block, want 1", block.Sequence)
	}

	// Deliver the second block in two reads.
	second := nextTapRead(t, pcm)
	second.samples[0], second.samples[1] = -1<<31, 1<<30
	second.reply <- tapReadResponse{frames: 1}
	tail := nextTapRead(t, pcm)
	for i := 0; i < TapBlockFrames-1; i++ {
		tail.samples[i*2], tail.samples[i*2+1] = 1<<29, -1<<30
	}
	tail.reply <- tapReadResponse{frames: TapBlockFrames - 1}
	select {
	case block := <-tap.Blocks():
		if block.Sequence != 2 || block.Frames != TapBlockFrames {
			t.Fatalf("received block sequence %d with %d frames, want 2 with %d", block.Sequence, block.Frames, TapBlockFrames)
		}
		if got, want := block.Samples[0], (StereoSample{Left: -1, Right: .5}); got != want {
			t.Errorf("first frame = %+v, want %+v", got, want)
		}
		for i, got := range block.Samples[1:] {
			if want := (StereoSample{Left: .25, Right: -.5}); got != want {
				t.Fatalf("frame %d = %+v, want %+v", i+1, got, want)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("the newest block was unavailable")
	}
}

func TestTapDiscontinuityDropsPartialBlockAndAdvancesSequence(t *testing.T) {
	tap, pcm, _ := newManualTap(t)

	first := nextTapRead(t, pcm)
	for index := 0; index < TapBlockFrames*tapChannels; index++ {
		first.samples[index] = 1 << 28
	}
	first.reply <- tapReadResponse{frames: TapBlockFrames}
	if block := <-tap.Blocks(); block.Sequence != 1 {
		t.Fatalf("first block sequence = %d, want 1", block.Sequence)
	}
	partial := nextTapRead(t, pcm)
	for index := 0; index < 4*tapChannels; index++ {
		partial.samples[index] = 1 << 29
	}
	partial.reply <- tapReadResponse{frames: 4}
	interrupted := nextTapRead(t, pcm)
	interrupted.reply <- tapReadResponse{err: errTapDiscontinuity}
	restarted := nextTapRead(t, pcm)
	for index := 0; index < TapBlockFrames*tapChannels; index++ {
		restarted.samples[index] = 1 << 30
	}
	restarted.reply <- tapReadResponse{frames: TapBlockFrames}
	block := <-tap.Blocks()
	if block.Sequence != 3 {
		t.Fatalf("post-discontinuity sequence = %d, want 3", block.Sequence)
	}
	if got, want := block.Samples[0], (StereoSample{Left: .5, Right: .5}); got != want {
		t.Fatalf("first post-discontinuity sample = %+v, want %+v", got, want)
	}
}

func TestTapReleasesCaptureAndClosesStream(t *testing.T) {
	disconnected := errors.New("capture device disconnected")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "close while idle"},
		{name: "capture device disappears", err: disconnected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tap, pcm, cancel := newManualTap(t)
			req := nextTapRead(t, pcm)
			if tc.err == nil {
				cancel()
			} else {
				req.reply <- tapReadResponse{err: tc.err}
			}
			select {
			case _, ok := <-tap.Blocks():
				if ok {
					t.Fatal("received samples after capture ended")
				}
			case <-time.After(time.Second):
				t.Fatal("visualizer stream remained open after capture ended")
			}
			select {
			case <-pcm.closed:
			default:
				t.Fatal("capture device was not released before the stream closed")
			}
			for range 2 {
				if err := tap.Close(); !errors.Is(err, tc.err) {
					t.Errorf("Close() = %v, want %v", err, tc.err)
				}
			}
		})
	}
}

func TestTapCanceledDuringOpenReleasesDeviceBeforeReturning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pcm := &manualTapPCM{closed: make(chan struct{})}

	tap, err := startTap(ctx, func() (tapPCM, error) {
		cancel()
		return pcm, nil
	})
	if tap != nil {
		t.Cleanup(func() { _ = tap.Close() })
		t.Error("received a capture stream after canceling during device setup")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("open error = %v, want context cancellation", err)
	}
	select {
	case <-pcm.closed:
	default:
		t.Error("capture device was not released before open returned")
	}
}
