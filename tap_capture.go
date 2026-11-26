package audio

import (
	"context"
	"errors"
	"fmt"
)

// TapBlockFrames is the number of stereo frames in one tap block.
const TapBlockFrames = 256

const tapChannels = 2

// A 20 ms graph cycle rounded up to a power of two can approach 40 ms.
// Give the fixed-rate tap room for a complete cycle plus scheduling jitter.
const tapBufferTimeUS = 48_000
const tapBufferFrames = TapSampleRate * tapBufferTimeUS / 1_000_000

// StereoSample holds one tap frame with signed samples scaled by 2^-31.
type StereoSample struct {
	Left, Right float32
}

// TapBlock is a contiguous block of samples at TapSampleRate. Sequence starts
// at one for each open tap. A gap marks dropped blocks or recovered capture
// discontinuity; its size does not measure the duration of lost PCM.
type TapBlock struct {
	Samples  [TapBlockFrames]StereoSample
	Frames   int
	Sequence uint64
}

// tapCapture delivers the newest complete block from the post-equalizer PCM.
// A tapCapture must not be copied. Close releases its resources even if no blocks
// are consumed.
type tapCapture struct {
	blocks chan TapBlock
	cancel context.CancelFunc
	done   chan struct{}
	err    error // published by closing done
}

var errTapDiscontinuity = errors.New("PCM tap discontinuity")

// openTapCapture opens the ALSA capture PCM named tap at 48 kHz in stereo S32_LE.
// ALSA open and setup are synchronous and cannot be interrupted. If ctx is
// canceled during setup, openTapCapture releases the handle before returning. After
// setup, cancellation stops capture and releases the handle.
func openTapCapture(ctx context.Context) (*tapCapture, error) {
	return startTap(ctx, openTapPCM)
}

// Blocks hands PCM to Tap's history and subscription publisher. The publisher
// drains this channel independently of the subscribers and never waits for them.
func (t *tapCapture) Blocks() <-chan TapBlock {
	return t.blocks
}

// Close stops capture, waits for the PCM handle to close, and returns any
// capture or close error. It is safe to call more than once or concurrently.
func (t *tapCapture) Close() error {
	t.cancel()
	<-t.done
	return t.err
}

// tapPCM has one owner. readFrames returns one or more frames or an error.
// The backend must honor cancellation while waiting for samples.
type tapPCM interface {
	readFrames(context.Context, []int32) (int, error)
	close() error
}

func startTap(ctx context.Context, open func() (tapPCM, error)) (*tapCapture, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pcm, openErr := open()
	if err := ctx.Err(); err != nil {
		if pcm != nil {
			if closeErr := pcm.close(); closeErr != nil {
				return nil, errors.Join(err, closeErr)
			}
		}
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}

	ctx, cancel := context.WithCancel(ctx)
	tap := &tapCapture{
		blocks: make(chan TapBlock),
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go tap.capture(ctx, pcm)
	return tap, nil
}

func (t *tapCapture) capture(ctx context.Context, pcm tapPCM) {
	defer close(t.done)
	defer close(t.blocks)
	defer t.cancel()
	defer func() {
		if err := pcm.close(); err != nil {
			t.err = errors.Join(t.err, err)
		}
	}()

	var raw [TapBlockFrames * tapChannels]int32
	var block TapBlock
	var sequence uint64
	hasPublished := false
	for ctx.Err() == nil {
		frames := 0
		for frames < TapBlockFrames {
			n, err := pcm.readFrames(ctx, raw[frames*tapChannels:])
			if err != nil {
				if errors.Is(err, errTapDiscontinuity) {
					frames = 0
					if hasPublished {
						sequence++
					}
					continue
				}
				if ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
					t.err = err
				}
				return
			}
			if n < 1 || n > TapBlockFrames-frames {
				t.err = fmt.Errorf("read PCM tap: invalid frame count %d", n)
				return
			}
			frames += n
		}
		if ctx.Err() != nil {
			return
		}
		sequence++
		block.Sequence = sequence
		block.Frames = frames
		for i := range block.Samples {
			const scale = 1.0 / (1 << 31)
			block.Samples[i] = StereoSample{
				Left:  float32(raw[tapChannels*i]) * scale,
				Right: float32(raw[tapChannels*i+1]) * scale,
			}
		}
		hasPublished = true

		select {
		case t.blocks <- block:
		case <-ctx.Done():
			return
		}
	}
}
