package pcm_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/pcm"
)

func ExampleSourceFromDecoder() {
	ctx := context.Background()
	input, err := os.Open("../testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	decoder, err := codec.OpenBlocks(ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	encoding := audio.PCMEncoding{Kind: audio.SignedPCM, Bits: 16}
	source, err := pcm.SourceFromDecoder[int16](decoder, encoding)
	if err != nil {
		panic(err)
	}

	var output bytes.Buffer
	format := source.PCMFormat()
	sink, err := pcm.NewRawSink[int16](&output, format, binary.LittleEndian)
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

	fmt.Printf("%d Hz, %d channels\n", format.RateHz, len(format.Layout))
	fmt.Println("PCM written:", output.Len() > 0)

	// Output:
	// 44100 Hz, 2 channels
	// PCM written: true
}
