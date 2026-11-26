package audio

import "context"

// TapSampleRate is the PCM tap sample rate in frames per second.
const TapSampleRate = 48_000

// Stereo holds one normalized floating-point PCM frame in left, right order.
type Stereo [2]float32

// TapReader provides on-demand snapshots of 48 kHz stereo PCM.
type TapReader interface {
	// ReadLatest copies up to len(dst) of the newest consecutive frames in
	// chronological order. It is concurrency-safe and never waits for samples.
	ReadLatest(dst []StereoSample) int
}

// Stream delivers 48 kHz stereo PCM in caller-sized batches.
type Stream interface {
	// Subscribe delivers batches of exactly framesPerBatch frames and closes
	// the channel on cancellation. It buffers a bounded number of batches
	// and discards the oldest when the consumer falls behind.
	Subscribe(ctx context.Context, framesPerBatch int) (<-chan StreamBatch, error)
}

// StreamBatch holds consecutive PCM frames. Receivers can retain Frames and
// should treat the slice as read-only.
type StreamBatch struct {
	Frames     []StereoSample
	Epoch      uint64 // Changes when capture restarts.
	FirstFrame uint64 // Offset within the epoch. Jumps indicate skipped frames.
}
