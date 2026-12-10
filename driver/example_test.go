package driver_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/synth"
)

func ExampleConnect() {
	ctx := context.Background()
	input, err := os.Open("song.flac")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()
	decoder, err := media.NewReader[float32](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	// An empty ID selects the system default output.
	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// Connect opens the device for the decoder's format and converts only
	// what the device refuses or changes. A 5.1 file on a stereo device is
	// downmixed with audio.ConvertLayout, and a rate the device changes is
	// matched with audio.ResampleSource.
	source, sink, err := driver.Connect(device, decoder)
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

func ExamplePlayback_SetMixing() {
	ctx := context.Background()
	input, err := os.Open("surround.flac")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()
	decoder, err := media.NewReader[float32](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// Set the mixing before Connect. MixAudio always opens the device layout,
	// so a 5.1 source reaches a stereo device through audio.ConvertLayout,
	// which scales the downmix so that it cannot clip.
	if err := device.SetMixing(driver.MixAudio); err != nil {
		panic(err)
	}
	source, sink, err := driver.Connect(device, decoder)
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

func ExamplePlaybackSource() {
	ctx := context.Background()
	open := func(name string) (audio.Source[float32], func()) {
		input, err := os.Open(name)
		if err != nil {
			panic(err)
		}
		decoder, err := media.NewReader[float32](ctx, input)
		if err != nil {
			_ = input.Close()
			panic(err)
		}
		return decoder, func() { _ = decoder.Close(); _ = input.Close() }
	}
	music, closeMusic := open("song.flac")
	defer closeMusic()
	effect, closeEffect := open("effect.wav")
	defer closeEffect()

	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// The first source sets the device format.
	main, sink, err := driver.Connect(device, music)
	if err != nil {
		panic(err)
	}
	// PlaybackSource converts the second source of the same sample type to
	// the negotiated rate and layout.
	second, err := driver.PlaybackSource(device, effect)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, main, second)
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

func ExampleConnect_loop() {
	ctx := context.Background()
	input, err := os.Open("song.flac")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()
	decoder, err := media.NewReader[float32](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()
	source, sink, err := driver.Connect(device, decoder)
	if err != nil {
		panic(err)
	}

	// Read into a buffer sized for the sink and write a view of the frames
	// that were read.
	buf := audio.BufferFor(sink)
	view := make(audio.Buffer[float32], len(buf))
	for {
		n, readErr := source.ReadFrames(buf)
		// Handle the frames a call returns before its error.
		for done := 0; done < n; {
			for ch := range view {
				view[ch] = buf[ch][done:n]
			}
			// WriteFrames may accept fewer frames than offered, so advance
			// by the count it returns.
			written, err := sink.WriteFrames(view)
			if err != nil {
				panic(err)
			}
			if written == 0 {
				panic("sink accepted no frames")
			}
			done += written
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			panic(readErr)
		}
	}
	if err := device.Drain(); err != nil {
		panic(err)
	}
}

func ExamplePlayback_Configure() {
	ctx := context.Background()
	device, err := driver.OpenPlayback(ctx, "")
	if err != nil {
		panic(err)
	}
	defer func() { _ = device.Close() }()

	// Ask for 48 kHz stereo float32. The device may open another rate, so
	// build the source from the format that Configure returns.
	format, err := device.Configure(audio.Format{
		RateHz:   48000,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("negotiated rate:", format.RateHz, "channels:", len(format.Layout))

	tone := synth.Track[float32]{
		Instrument: synth.Sine[float32]{},
		Notes:      []synth.Note{{Duration: 2 * time.Second, FrequencyHz: 440, Gain: 0.2}},
	}
	score, err := synth.NewScore(format, 2*time.Second, tone)
	if err != nil {
		panic(err)
	}
	// The device is configured, so Connect keeps the negotiated format.
	source, sink, err := driver.Connect[float32](device, score)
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
