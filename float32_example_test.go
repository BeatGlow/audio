package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/mod"
)

func ExampleMixer_float32Playback() {
	ctx := context.Background()

	// Decode an AAC file as float32 PCM. Keep the input open until decoding ends.
	input, err := os.Open("testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()
	decoder, err := audio.NewDecoder[float32](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()
	format := decoder.PCMFormat()

	// Load a MOD and render it at the decoder's rate and channel layout.
	moduleFile, err := os.Open("internal/test/tracker/module-replay/testdata/ode-to-joy.mod")
	if err != nil {
		panic(err)
	}
	defer func() { _ = moduleFile.Close() }()
	module, err := mod.Load(moduleFile)
	if err != nil {
		panic(err)
	}
	replay, config, err := mod.NewReplay[float32](module)
	if err != nil {
		panic(err)
	}
	player, err := tracker.NewReplayPlayer(format, replay, config)
	if err != nil {
		panic(err)
	}

	// A Buffer has one slice per channel. Only the first n frames of each
	// slice are valid after ReadFrames. Restart so the mixer starts at zero.
	const frames = 256
	preview := make(audio.Buffer[float32], len(format.Layout))
	for ch := range preview {
		preview[ch] = make([]float32, frames)
	}
	n, err := player.ReadFrames(preview)
	if err != nil {
		panic(err)
	}
	if err := player.Restart(); err != nil {
		panic(err)
	}

	// Write interleaved PCM to memory so this example runs without a device.
	// For playback, use driver.OpenPlayback as the sink. Open the device
	// first, adapt the decoder and build the player to match its PCMFormat,
	// then drain and close the device after the mix.
	var pcm bytes.Buffer
	sink, err := audio.NewRawSink[float32](&pcm, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, decoder, player)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(ctx); err != nil {
		panic(err)
	}

	fmt.Printf("%d Hz, %d channels, %d preview frames, wrote PCM: %t\n",
		format.RateHz, len(format.Layout), n, pcm.Len() > 0)

	// Output: 44100 Hz, 2 channels, 256 preview frames, wrote PCM: true
}
