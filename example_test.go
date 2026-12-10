package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func ExampleDeinterleave() {
	pcm := audio.Samples[int16]{1, 10, 2, 20}
	planes := audio.Deinterleave(nil, pcm, 2)
	fmt.Println(planes[0], planes[1])
	fmt.Println(audio.Interleave(nil, planes))

	// Output:
	// [1 2] [10 20]
	// [1 10 2 20]
}

// Read PCM in caller-owned channel planes.
func ExampleSource() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	source, err := audio.NewRawSource[uint8](
		bytes.NewReader([]byte{128, 192}),
		format,
		binary.LittleEndian,
	)
	if err != nil {
		panic(err)
	}
	dst := audio.Buffer[uint8]{make([]uint8, 2)}
	n, err := source.ReadFrames(dst)
	fmt.Printf("% x %v\n", dst[0][:n], err)

	// Output: 80 c0 <nil>
}

// Send one plane per channel, in the order reported by PCMFormat.
func ExampleSink() {
	var output bytes.Buffer
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.StereoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	sink, err := audio.NewRawSink[uint8](&output, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	n, err := sink.WriteFrames(audio.Buffer[uint8]{
		{128, 192},
		{64, 128},
	})
	fmt.Printf("%d % x %v\n", n, output.Bytes(), err)

	// Output: 2 80 40 c0 80 <nil>
}

func ExampleMixer() {
	// Both sources and the sink use the same PCM format.
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	var sources []audio.Source[uint8]
	// In unsigned 8-bit PCM, 0x80 represents silence.
	for _, samples := range [][]byte{
		{0x90, 0x90},
		{0xa0, 0x80},
	} {
		source, err := audio.NewRawSource[uint8](
			bytes.NewReader(samples),
			format,
			binary.LittleEndian,
		)
		if err != nil {
			panic(err)
		}
		sources = append(sources, source)
	}

	var output bytes.Buffer
	sink, err := audio.NewRawSink[uint8](&output, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, sources...)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(context.Background()); err != nil {
		panic(err)
	}
	fmt.Printf("% x\n", output.Bytes())

	// Output: b0 90
}

// A sink can tell the mixer its preferred block size.
type oneFrameSink struct {
	audio.Sink[uint8]
}

func (oneFrameSink) PreferredBlockFrames() int { return 1 }

func (s oneFrameSink) WriteFrames(src audio.Buffer[uint8]) (int, error) {
	if src.Frames() > 1 {
		panic("expected a one-frame block")
	}
	return s.Sink.WriteFrames(src)
}

func ExampleBlockSizeHint() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	source, err := audio.NewRawSource[uint8](
		bytes.NewReader([]byte{128, 192}),
		format,
		binary.LittleEndian,
	)
	if err != nil {
		panic(err)
	}
	var output bytes.Buffer
	sink, err := audio.NewRawSink[uint8](&output, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}

	mix, err := audio.NewMixer(oneFrameSink{Sink: sink}, source)
	if err != nil {
		panic(err)
	}
	if err := mix.Run(context.Background()); err != nil {
		panic(err)
	}
	fmt.Printf("% x\n", output.Bytes())

	// Output: 80 c0
}

func ExampleFrameCounter() {
	file, err := os.Open("testdata/mono-levels-16000.flac")
	if err != nil {
		panic(err)
	}
	defer func() { _ = file.Close() }()

	decoder, err := media.NewReader[float32](
		context.Background(),
		file,
		media.WithRateHz(48000),
	)
	if err != nil {
		panic(err)
	}
	defer func() { _ = decoder.Close() }()

	// Check the optional capability. Counts use the output sample rate.
	if counter, ok := decoder.(audio.FrameCounter); ok {
		frames, known := counter.FrameCount()
		fmt.Println(decoder.PCMFormat().RateHz, known, frames > 0)
	}

	// Output: 48000 true true
}

func ExampleFrameSeeker() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	source, err := audio.NewRawSource[uint8](
		bytes.NewReader([]byte{128, 192}),
		format,
		binary.LittleEndian,
	)
	if err != nil {
		panic(err)
	}
	// This input is seekable and frame-aligned.
	if seeker, ok := source.(audio.FrameSeeker); ok {
		if err := seeker.SeekFrame(1); err != nil {
			panic(err)
		}
		dst := audio.Buffer[uint8]{{0}}
		n, err := source.ReadFrames(dst)
		fmt.Printf("% x %v\n", dst[0][:n], err)
	}

	// Output: c0 <nil>
}

func ExampleDurationSource() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.UnsignedPCM,
			Bits: 8,
		},
	}
	source, err := audio.NewRawSource[uint8](
		bytes.NewReader([]byte{128, 192}),
		format,
		binary.LittleEndian,
	)
	if err != nil {
		panic(err)
	}
	if timed, ok := source.(audio.DurationSource); ok {
		duration, known := timed.Duration()
		fmt.Println(duration, known)
	}

	// Output: 250µs true
}

// A generic helper can accept the sample types used by audio.Buffer.
func firstSample[T audio.Sample](plane []T) T { return plane[0] }

func ExampleSample() {
	fmt.Println(firstSample([]int16{1200}), firstSample([]float32{0.5}))

	// Output: 1200 0.5
}
