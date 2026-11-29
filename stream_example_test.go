package audio_test

import (
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/waveform"
)

func ExampleStreamBatch() {
	// Each captured batch contains 25 ms of normalized 48 kHz stereo PCM.
	const framesPerBatch = waveform.DefaultLiveFramesPerPoint
	history, err := audio.NewHistory[float32](audio.Format{
		RateHz: waveform.DefaultLiveSampleRate,
		Layout: audio.StereoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, 3*framesPerBatch)
	if err != nil {
		panic(err)
	}
	var live waveform.StreamWaveForm
	epoch, firstFrame := uint64(1), uint64(0)
	planes := audio.Buffer[float32]{
		make([]float32, framesPerBatch),
		make([]float32, framesPerBatch),
	}

	deliver := func(left, right float32) {
		frames := make([]audio.StereoSample, framesPerBatch)
		for i := range frames {
			frames[i] = audio.StereoSample{
				Left:  left,
				Right: right,
			}
			planes[0][i], planes[1][i] = left, right
		}
		batch := audio.StreamBatch{
			Frames:     frames,
			Epoch:      epoch,
			FirstFrame: firstFrame,
		}
		if err := history.AddBlock(planes, epoch, firstFrame); err != nil {
			panic(err)
		}
		firstFrame += uint64(len(frames))
		live.AddBatch(batch)
	}

	deliver(0.5, -0.25)
	// Capture advanced by another batch, but those samples were dropped.
	firstFrame += framesPerBatch
	deliver(0.25, -0.75)

	var peaks [3][2]float32
	n := live.ReadLatest(peaks[:])
	fmt.Println("Web waveform:", peaks[:n])

	screen := audio.Buffer[float32]{
		make([]float32, 2*framesPerBatch),
		make([]float32, 2*framesPerBatch),
	}
	_, ready := history.SnapshotConsecutive(screen)
	fmt.Println("Consecutive screen samples after the gap:", ready)

	// A restarted capture has a new epoch and starts counting from zero.
	epoch++
	firstFrame = 0
	deliver(0.125, 0.5)

	n = live.ReadLatest(peaks[:])
	fmt.Println("Web waveform after restart:", peaks[:n])
	_, ready = history.SnapshotConsecutive(audio.Buffer[float32]{
		screen[0][:framesPerBatch],
		screen[1][:framesPerBatch],
	})
	fmt.Println("Consecutive screen samples after restart:", ready)

	// Output:
	// Web waveform: [[0.5 0.25] [0 0] [0.25 0.75]]
	// Consecutive screen samples after the gap: false
	// Web waveform after restart: [[0.125 0.5]]
	// Consecutive screen samples after restart: true
}
