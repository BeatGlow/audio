package audio

import (
	"context"
	"testing"
	"time"
)

type testCaptureTap struct {
	ctx    context.Context
	input  chan TapBlock
	blocks chan TapBlock
	closed chan struct{}
}

func (t *testCaptureTap) Blocks() <-chan TapBlock { return t.blocks }

func (t *testCaptureTap) Close() error {
	close(t.closed)
	return nil
}

func newSharedTapTestCapture(t *testing.T, ctx context.Context) (*Tap, <-chan *testCaptureTap) {
	t.Helper()
	opened := make(chan *testCaptureTap, 4)
	pcm := &Tap{
		ctx: ctx,
		open: func(ctx context.Context) (captureTap, error) {
			tap := &testCaptureTap{
				ctx: ctx, input: make(chan TapBlock), blocks: make(chan TapBlock), closed: make(chan struct{}),
			}
			go func() {
				defer close(tap.blocks)
				for {
					select {
					case <-ctx.Done():
						return
					case block := <-tap.input:
						select {
						case tap.blocks <- block:
						case <-ctx.Done():
							return
						}
					}
				}
			}()
			opened <- tap
			return tap, nil
		},
	}
	t.Cleanup(pcm.Close)
	return pcm, opened
}

func (t *testCaptureTap) send(ctx context.Context, seq uint64) bool {
	block := TapBlock{Sequence: seq, Frames: TapBlockFrames}
	for i := range block.Samples {
		block.Samples[i].Left = float32((seq-1)*TapBlockFrames + uint64(i) + 1)
	}
	// The tests send only while the tap has active demand.
	select {
	case t.input <- block:
		return true
	case <-ctx.Done():
		return false
	}
}

func awaitPCMTestValue[T any](t *testing.T, ctx context.Context, ch <-chan T) (T, bool) {
	t.Helper()
	select {
	case value, open := <-ch:
		return value, open
	case <-ctx.Done():
		t.Fatal("timed out waiting for PCM")
		var zero T
		return zero, false
	}
}

func TestSharedTapStreamKeepsConsecutiveBatchesFromACaptureBurst(t *testing.T) {
	for _, tc := range []struct {
		name      string
		batchSize int
	}{
		{name: "half blocks", batchSize: TapBlockFrames / 2},
		{name: "single frames", batchSize: 1},
		{name: "one second", batchSize: TapSampleRate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSharedTapStreamBurst(t, tc.batchSize)
		})
	}
}

func testSharedTapStreamBurst(t *testing.T, batchSize int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pcm, opened := newSharedTapTestCapture(t, ctx)
	page := pcm.NewSession()
	page.Resume(ctx)
	batches, err := page.Subscribe(ctx, batchSize)
	if err != nil {
		t.Fatal(err)
	}
	tap, _ := awaitPCMTestValue(t, ctx, opened)
	// Deliver several blocks before the page's worker is scheduled. A single
	// ALSA wakeup can carry this much PCM, which the visualizer needs intact.
	wantFrames := max(2*TapBlockFrames, batchSize)
	blocks := max(3, (wantFrames-1)/TapBlockFrames+1)
	for sequence := 1; sequence <= blocks; sequence++ {
		if !tap.send(ctx, uint64(sequence)) {
			t.Fatal("capture stalled during a burst")
		}
	}
	for first := uint64(0); first < uint64(wantFrames); first += uint64(batchSize) {
		batch, ok := awaitPCMTestValue(t, ctx, batches)
		if !ok || batch.FirstFrame != first || len(batch.Frames) != batchSize {
			t.Fatalf("received %d frames at %d, want %d at %d", len(batch.Frames), batch.FirstFrame, batchSize, first)
		}
		if batch.Frames[0].Left != float32(first+1) ||
			batch.Frames[batchSize-1].Left != float32(first+uint64(batchSize)) {
			t.Fatalf("incorrect PCM samples in batch at %d", first)
		}
	}
}

func TestSharedTapParentCancellationClosesStreamDuringDeviceOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	parent, cancelParent := context.WithCancel(ctx)
	defer cancelParent()
	opening := make(chan struct{})
	release := make(chan struct{})
	pcm := newTap(parent, func(ctx context.Context) (captureTap, error) {
		close(opening)
		<-release
		return nil, ctx.Err()
	})
	defer pcm.Close()
	defer close(release)
	page := pcm.NewSession()
	page.Resume(ctx)
	batches, err := page.Subscribe(ctx, TapBlockFrames)
	if err != nil {
		t.Fatal(err)
	}
	awaitPCMTestValue(t, ctx, opening)
	cancelParent()
	if _, open := awaitPCMTestValue(t, ctx, batches); open {
		t.Fatal("parent cancellation left PCM readable while device open was blocked")
	}
}

func TestSharedTapStreamDropsOldBatchesAndClosesOnUnsubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pcm, opened := newSharedTapTestCapture(t, ctx)
	page := pcm.NewSession()
	page.Resume(ctx)
	streamCtx, stop := context.WithCancel(ctx)
	defer stop()
	const batchSize = TapBlockFrames / 2
	batches, err := page.Subscribe(streamCtx, batchSize)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page.Subscribe(ctx, batchSize); err == nil {
		t.Fatal("two subscriptions accepted for one page")
	}
	tap, _ := awaitPCMTestValue(t, ctx, opened)
	// Stall the subscriber through several capture bursts, then check that
	// it has fresh PCM immediately and discards all queued PCM on unsubscribe.
	for seq := uint64(1); seq <= 30; seq++ {
		if !tap.send(ctx, seq) {
			t.Fatal("an unread batch stalled PCM capture")
		}
	}
	want := uint64(28*TapBlockFrames - TapSampleRate/20)
	first, ok := awaitPCMTestValue(t, ctx, batches)
	if !ok || first.FirstFrame < want {
		t.Fatalf("stalled subscriber received stale frames at %d, want at least %d", first.FirstFrame, want)
	}
	want = uint64(28*TapBlockFrames + batchSize)
	for {
		batch, ok := awaitPCMTestValue(t, ctx, batches)
		if !ok {
			t.Fatal("subscription closed before cancellation")
		}
		if batch.FirstFrame < want {
			continue
		}
		if batch.FirstFrame != want || len(batch.Frames) != batchSize ||
			batch.Frames[0].Left != float32(want+1) ||
			batch.Frames[batchSize-1].Left != float32(want+batchSize) {
			t.Fatalf("batch = %+v, want %d consecutive frames at %d", batch, batchSize, want)
		}
		break
	}
	stop()
	awaitPCMTestValue(t, ctx, tap.closed)
	if _, open := awaitPCMTestValue(t, ctx, batches); open {
		t.Fatal("canceled subscription remained readable")
	}
}

func TestSharedTapReaderKeepsCaptureAndResumeStartsFresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	pcm, opened := newSharedTapTestCapture(t, ctx)
	page := pcm.NewSession()
	hidden := pcm.NewSession()
	visible, suspend := context.WithCancel(ctx)
	defer suspend()
	page.Resume(visible)
	if n := page.ReadLatest(nil); n != 0 {
		t.Fatalf("empty read returned %d frames", n)
	}
	dst := make([]StereoSample, 2)
	if n := hidden.ReadLatest(dst); n != 0 {
		t.Fatalf("hidden page read %d frames", n)
	}
	if n := page.ReadLatest(dst); n != 0 {
		t.Fatalf("first read returned %d frames before tap data arrived", n)
	}
	tap, _ := awaitPCMTestValue(t, ctx, opened)
	streamCtx, unsubscribe := context.WithCancel(visible)
	defer unsubscribe()
	batches, err := page.Subscribe(streamCtx, TapBlockFrames)
	if err != nil {
		t.Fatal(err)
	}
	if !tap.send(ctx, 1) {
		t.Fatal("tap did not accept PCM")
	}
	first, _ := awaitPCMTestValue(t, ctx, batches)
	if n := page.ReadLatest(dst); n != 2 || dst[0].Left != TapBlockFrames-1 || dst[1].Left != TapBlockFrames {
		t.Fatalf("latest PCM = %v (%d frames)", dst, n)
	}
	unsubscribe()
	if _, open := awaitPCMTestValue(t, ctx, batches); open {
		t.Fatal("canceled subscription did not close")
	}
	if tap.ctx.Err() != nil {
		t.Fatal("unsubscribing stopped capture despite active reader demand")
	}
	suspend()
	page.Suspend()
	awaitPCMTestValue(t, ctx, tap.closed)
	if n := page.ReadLatest(dst); n != 0 {
		t.Fatalf("suspended page read %d frames", n)
	}
	page.Resume(ctx)
	if n := page.ReadLatest(dst); n != 0 {
		t.Fatalf("resumed page read %d stale frames", n)
	}
	resumed, _ := awaitPCMTestValue(t, ctx, opened)
	batches, err = page.Subscribe(ctx, TapBlockFrames)
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.send(ctx, 1) {
		t.Fatal("reopened tap did not accept PCM")
	}
	fresh, _ := awaitPCMTestValue(t, ctx, batches)
	if fresh.Epoch <= first.Epoch || fresh.FirstFrame != 0 || len(fresh.Frames) != TapBlockFrames {
		t.Fatalf("resumed batch has epoch %d, offset %d, and %d frames after epoch %d",
			fresh.Epoch, fresh.FirstFrame, len(fresh.Frames), first.Epoch)
	}
}

func TestSharedTapDeliversCapturedPCMToReaderAndStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	device := &manualTapPCM{requests: make(chan tapReadRequest), closed: make(chan struct{})}
	sourceCtx, cancelSource := context.WithCancel(ctx)
	defer cancelSource()
	source := newTap(sourceCtx, func(ctx context.Context) (captureTap, error) {
		return startTap(ctx, func() (tapPCM, error) { return device, nil })
	})
	defer source.Close()
	session := source.NewSession()
	session.Resume(ctx)
	var reader TapReader = session
	var stream Stream = session
	batches, err := stream.Subscribe(ctx, TapBlockFrames)
	if err != nil {
		t.Fatal(err)
	}

	read := nextTapRead(t, device)
	for frame := range TapBlockFrames {
		read.samples[frame*2], read.samples[frame*2+1] = 1<<30, -1<<29
	}
	read.reply <- tapReadResponse{frames: TapBlockFrames}
	batch, open := awaitPCMTestValue(t, ctx, batches)
	want := StereoSample{Left: .5, Right: -.25}
	if !open || len(batch.Frames) != TapBlockFrames || batch.Frames[0] != want {
		t.Fatalf("stream received invalid captured PCM: open=%t, frames=%d", open, len(batch.Frames))
	}
	var samples [TapBlockFrames]StereoSample
	if n := reader.ReadLatest(samples[:]); n != len(samples) || samples[0] != want {
		t.Fatalf("reader got %d frames starting with %+v, want %d starting with %+v", n, samples[0], len(samples), want)
	}
	cancelSource()
	awaitPCMTestValue(t, ctx, device.closed)
	if _, open := awaitPCMTestValue(t, ctx, batches); open {
		t.Fatal("tap source cancellation left the PCM stream open")
	}
}
