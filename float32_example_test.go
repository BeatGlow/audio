package audio_test

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/xm"
)

func ExampleMixer_float32Playback() {
	ctx := context.Background()
	input, err := os.Open("song.xm")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	// Decode a preview into one float32 slice per channel.
	decoder, err := audio.NewDecoder[float32](ctx, input)
	if err != nil {
		panic(err)
	}
	preview := make(audio.Buffer[float32], len(decoder.PCMFormat().Layout))
	for ch := range preview {
		preview[ch] = make([]float32, 256)
	}
	n, readErr := decoder.ReadFrames(preview)
	if err := decoder.Close(); err != nil {
		panic(err)
	}
	if readErr != nil && readErr != io.EOF {
		panic(readErr)
	}
	fmt.Printf("Decoded %d preview frames\n", n)

	// Rewind the same file and load the tracker song for playback.
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		panic(err)
	}
	song, err := xm.Load(input)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Playing %s\n", song.Title)
	replay, config, err := xm.NewReplay[float32](song)
	if err != nil {
		panic(err)
	}

	device, err := driver.OpenPlayback(ctx, 48000, 2)
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// The tracker player renders directly in the device's negotiated format.
	player, err := tracker.NewReplayPlayer(device.PCMFormat(), replay, config)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(device, player)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(ctx); err != nil {
		panic(err)
	}
	if err := device.Drain(); err != nil {
		panic(err)
	}
}
