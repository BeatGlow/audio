package audio

// Stereo holds one normalized floating-point PCM frame in left, right order.
type Stereo [2]float32

// StereoSample holds one normalized floating-point stereo PCM frame.
type StereoSample struct {
	Left, Right float32
}

// StreamBatch holds consecutive PCM frames. Receivers can retain Frames and
// should treat the slice as read-only.
type StreamBatch struct {
	Frames     []StereoSample
	Epoch      uint64 // Changes when the stream restarts.
	FirstFrame uint64 // Offset within the epoch. Jumps indicate skipped frames.
}
