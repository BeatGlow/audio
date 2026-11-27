package audio

// Stereo holds one normalized floating-point PCM frame in left, right order.
type Stereo [2]float32

// StereoSample holds one normalized floating-point stereo PCM frame.
type StereoSample struct {
	Left, Right float32
}

// StreamBatch holds consecutive normalized stereo PCM frames from a
// caller-owned stream. Receivers can retain Frames and should treat the slice
// as read-only. Count dropped frames in the next FirstFrame. On restart,
// increase Epoch and start FirstFrame at zero.
type StreamBatch struct {
	Frames     []StereoSample
	Epoch      uint64 // Increases when the stream restarts.
	FirstFrame uint64 // Offset within the epoch. Jumps indicate skipped frames.
}
