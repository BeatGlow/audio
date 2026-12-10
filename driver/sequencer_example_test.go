package driver_test

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

func ExampleConnect_sequencer() {
	ctx := context.Background()
	input, err := os.Open("song.xm")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	// Decode a preview into one float32 slice per channel.
	decoder, err := media.NewReader[float32](ctx, input)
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

	// Rewind the same file and load the sequencer song for playback.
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

	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// The sequencer player renders directly in the device's negotiated format.
	negotiated, err := device.Configure(audio.Format{
		RateHz:   48000,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	})
	if err != nil {
		panic(err)
	}
	player, err := sequencer.NewReplayPlayer(negotiated, replay, config)
	if err != nil {
		panic(err)
	}
	source, sink, err := driver.Connect[float32](device, player)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, source)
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
