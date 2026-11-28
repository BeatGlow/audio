package audio_test

import (
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp"
)

func ExampleStreamBatch() {
	// Each captured batch contains 25 ms of normalized 48 kHz stereo PCM.
	const framesPerBatch = 48_000 / 40
	history := audio.NewHistory(3 * framesPerBatch)
	var waveform audio.StreamWaveForm
	epoch, firstFrame := uint64(1), uint64(0)

	deliver := func(left, right float32) {
		frames := make([]audio.StereoSample, framesPerBatch)
		for i := range frames {
			frames[i] = audio.StereoSample{Left: left, Right: right}
		}
		batch := audio.StreamBatch{Frames: frames, Epoch: epoch, FirstFrame: firstFrame}
		firstFrame += uint64(len(frames))
		history.AddBatch(batch)
		waveform.AddBatch(batch)
	}

	deliver(0.5, -0.25)
	// Capture advanced by another batch, but those samples were dropped.
	firstFrame += framesPerBatch
	deliver(0.25, -0.75)

	var peaks [3][2]float32
	n := waveform.ReadLatest(peaks[:])
	fmt.Println("Web waveform:", peaks[:n])

	screen := make([]dsp.Stereo, 2*framesPerBatch)
	_, ready := history.SnapshotConsecutive(screen)
	fmt.Println("Consecutive screen samples after the gap:", ready)

	// A restarted capture has a new epoch and starts counting from zero.
	epoch++
	firstFrame = 0
	deliver(0.125, 0.5)

	n = waveform.ReadLatest(peaks[:])
	fmt.Println("Web waveform after restart:", peaks[:n])
	_, ready = history.SnapshotConsecutive(screen[:framesPerBatch])
	fmt.Println("Consecutive screen samples after restart:", ready)

	// Output:
	// Web waveform: [[0.5 0.25] [0 0] [0.25 0.75]]
	// Consecutive screen samples after the gap: false
	// Web waveform after restart: [[0.125 0.5]]
	// Consecutive screen samples after restart: true
}
