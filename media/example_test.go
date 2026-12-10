package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	codec "github.com/BeatGlow/audio/media/codec/flac"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/media/container/flac"
	"github.com/BeatGlow/audio/media/container/wave"
	"github.com/BeatGlow/audio/tag"
)

func ExampleNewReader() {
	ctx := context.Background()
	input, err := os.Open("../testdata/aac-lc-stereo-44100.m4a")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	reader, err := media.NewReader[int16](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = reader.Close() }()

	format := reader.PCMFormat()
	var output bytes.Buffer
	sink, err := audio.NewRawSink[int16](&output, format, binary.LittleEndian)
	if err != nil {
		panic(err)
	}
	mixer, err := audio.NewMixer(sink, reader)
	if err != nil {
		panic(err)
	}
	if err := mixer.Run(ctx); err != nil {
		panic(err)
	}

	fmt.Printf(
		"%d Hz, %d channels, PCM written %t\n",
		format.RateHz,
		len(format.Layout),
		output.Len() > 0,
	)
	// Output: 44100 Hz, 2 channels, PCM written true
}

func ExampleProbe() {
	input, err := os.Open("../testdata/mp3-left-44100.mp3")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	info, err := media.Probe(context.Background(), input)
	if err != nil {
		panic(err)
	}
	stream := info.Streams[0]
	fmt.Println(info.Container, stream.Codec, stream.Format.RateHz)

	// Output: mp3 mp3 44100
}

func ExampleNewReader_metadata() {
	input, err := os.Open("../testdata/flac-stereo-24.oga")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	reader, err := media.NewReader[float32](context.Background(), input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = reader.Close() }()

	// The initial snapshot has the file tags and artwork before any PCM read.
	metadata := reader.Metadata()
	fmt.Println("title:", metadata.Title())
	for _, image := range metadata.Artwork() {
		fmt.Printf("artwork: %s, role %v, %d bytes\n", image.MIMEType, image.Role, image.Size)
	}
	fmt.Println("artwork count:", len(metadata.Artwork()))

	// Output:
	// title: FLAC tones
	// artwork count: 0
}

func ExampleNewWriter() {
	ctx := context.Background()
	left := []int16{0, 1000, 2000, 3000}
	right := []int16{0, -1000, -2000, -3000}
	format := audio.Format{
		RateHz:   48000,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}

	// A WAVE file holds PCM or G.711. CodecFor picks the PCM codec that
	// stores this encoding.
	container := wave.Container{}
	id, err := container.CodecFor(format.Encoding)
	if err != nil {
		panic(err)
	}
	registered, ok := media.LookupCodec(id)
	if !ok {
		panic("codec is not registered")
	}

	// With a declared frame count the destination need not seek.
	var output bytes.Buffer
	writer, err := media.NewWriter[int16](ctx, &output, container, registered.(media.EncodeCodec), format,
		media.WithFrameCount(int64(len(left))))
	if err != nil {
		panic(err)
	}
	if _, err := writer.WriteFrames(audio.Buffer[int16]{left, right}); err != nil {
		_ = writer.Abort()
		panic(err)
	}
	if err := writer.Close(); err != nil {
		panic(err)
	}

	info, err := media.Probe(ctx, bytes.NewReader(output.Bytes()))
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Container, info.Streams[0].Codec, info.Streams[0].Frames)
	// Output: wave pcm-s16le 4
}

func ExampleNewWriter_transcode() {
	ctx := context.Background()
	input, err := os.Open("../testdata/mono-levels-16000.flac")
	if err != nil {
		panic(err)
	}
	defer func() { _ = input.Close() }()

	reader, err := media.NewReader[int32](ctx, input)
	if err != nil {
		panic(err)
	}
	defer func() { _ = reader.Close() }()

	// Write what the reader produces, in the format it reports. The reader
	// knows its length, so the output needs no seeking.
	format := reader.PCMFormat()
	frames, _ := reader.(audio.FrameCounter).FrameCount()
	container := wave.Container{}
	id, err := container.CodecFor(format.Encoding)
	if err != nil {
		panic(err)
	}
	registered, _ := media.LookupCodec(id)

	var output bytes.Buffer
	writer, err := media.NewWriter[int32](ctx, &output, container, registered.(media.EncodeCodec), format,
		media.WithFrameCount(frames),
		media.WithMetadata(reader.Metadata()), // Keep the reader open until NewWriter returns.
	)
	if err != nil {
		panic(err)
	}

	for {
		block, err := reader.NextBlock() // Borrowed until the next read.
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = writer.Abort()
			panic(err)
		}
		for rest := slices.Clone(block); rest.Frames() > 0; {
			n, err := writer.WriteFrames(rest)
			if err != nil {
				_ = writer.Abort()
				panic(err)
			}
			for ch := range rest {
				rest[ch] = rest[ch][n:]
			}
		}
	}
	if err := writer.Close(); err != nil {
		panic(err)
	}
	fmt.Println(frames, output.Len() > 44)
	// Output: 16384 true
}

func releaseMetadata(coverJPEG []byte) tag.Metadata {
	fields := []tag.SourceTag{
		{Key: tag.Title, Values: []string{"Night Flight"}},
		{Key: tag.Artists, Values: []string{"Pine Radio", "Mara Vale"}},
		{Key: tag.Album, Values: []string{"After Hours"}},
	}

	var artwork []tag.Artwork
	if len(coverJPEG) > 0 {
		cover := tag.NewArtwork("image/jpeg", tag.ArtworkFront,
			"Front cover", int64(len(coverJPEG)),
			func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(coverJPEG)), nil
			})
		artwork = append(artwork, cover)
	}
	return tag.NewMetadata(fields, artwork)
}

func ExampleWithMetadata() {
	ctx := context.Background()
	coverJPEG := []byte("\xff\xd8\xff\xe0 not a real picture")
	pcm := audio.Format{
		RateHz:   44100,
		Layout:   audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}

	var dst bytes.Buffer
	w, err := media.NewWriter[int32](ctx, &dst, flac.Container{}, codec.Codec{}, pcm,
		media.WithMetadata(releaseMetadata(coverJPEG)))
	if err != nil {
		panic(err)
	}
	if _, err := w.WriteFrames(audio.Buffer[int32]{make([]int32, 1024)}); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}

	info, err := media.Probe(ctx, bytes.NewReader(dst.Bytes()))
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Metadata.Title(), info.Metadata.Artists(), len(info.Metadata.Artwork()))
	// Output: Night Flight [Pine Radio Mara Vale] 1
}
