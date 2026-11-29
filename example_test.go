package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
)

func ExampleNewDecoder() {
	ctx := context.Background()
	input, err := os.Open("testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	decoder, err := audio.NewDecoder[int16](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	format := decoder.PCMFormat()
	var output bytes.Buffer
	sink, err := audio.NewRawSink[int16](&output, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, decoder)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(ctx); err != nil {
		panic(err)
	}

	fmt.Printf("%d Hz, %d channels, PCM written %t\n", format.RateHz, len(format.Layout), output.Len() > 0)
	// Output: 44100 Hz, 2 channels, PCM written true
}
