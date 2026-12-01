package audio_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio/codec/aac/adts"
	mp3stream "github.com/BeatGlow/audio/codec/mp3/bitstream"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
)

func TestCodecOpenKeepsTaggedMP3GaplessAndDistinguishesTaggedAAC(t *testing.T) {
	const frames = 8193
	t.Run("tagged mono MP3", func(t *testing.T) {
		data := readDecoderFixture(t, "mp3-gapless-mono-44100.mp3")
		source := struct{ io.Reader }{bytes.NewReader(data)}
		decoder, err := audio.NewDecoder[float32](t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if got := decoder.(audio.RegisteredFormatSource).RegisteredFormat(); got != mp3stream.Identifier {
			t.Fatalf("registered format = %q, want MP3", got)
		}
		if channels, depth := len(decoder.PCMFormat().Layout), decoder.PCMFormat().Encoding.Bits; channels != 1 || depth != 32 {
			t.Fatalf("MP3 PCM format = %d channels at %d bits, want mono at 32 bits", channels, depth)
		}
		var decoded int
		decoded, err = countTestBlocks(decoder)
		if err != nil || decoded != frames {
			t.Fatalf("gapless decode produced %d frames with error %v, want %d frames", decoded, err, frames)
		}
	})
	t.Run("ID3 does not identify tagged AAC as MP3", func(t *testing.T) {
		data := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x12TIT2\x00\x00\x00\x08\x00\x00\x03Station"), readDecoderFixture(t, "aac-48000.adts")...)
		decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = decoder.Close() })
		if got := decoder.(audio.RegisteredFormatSource).RegisteredFormat(); got != adts.Identifier || decoder.Metadata().Title() != "Station" {
			t.Fatalf("registered format = %q, title = %q", got, decoder.Metadata().Title())
		}
		if block, err := decoder.NextBlock(); err != nil || block.Frames() == 0 {
			t.Fatalf("tagged AAC produced %d frames with %v", block.Frames(), err)
		}
		if got := codec.ReadSourceFormat(bytes.NewReader(data)); got.Codec != adts.Identifier || got.SampleRateHz != 48_000 {
			t.Fatalf("tagged AAC source format = %+v", got)
		}
	})
}

func TestCodecOpenSkipsLargeMP3Artwork(t *testing.T) {
	const tagSize = 128 << 10
	raw := readDecoderFixture(t, "mp3-left-44100.mp3")
	tag := make([]byte, 10+tagSize)
	copy(tag, "ID3\x04\x00\x00\x00\x08\x00\x00") // 128 KiB synchsafe size.
	data := append(tag, raw...)
	decode := func(t *testing.T, source io.Reader) {
		t.Helper()
		decoder, err := audio.NewDecoder[float32](t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := countTestBlocks(decoder); err != nil || decoded == 0 {
			t.Fatalf("decoded %d MP3 samples after the tag with error %v", decoded, err)
		}
	}
	t.Run("file containing large artwork", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "artwork.mp3")
		const prefix = "start before MP3"
		if err := os.WriteFile(path, append([]byte(prefix), data...), 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := file.Close(); err != nil {
				t.Error(err)
			}
		})
		if _, err := file.Seek(int64(len(prefix)), io.SeekStart); err != nil {
			t.Fatal(err)
		}
		decode(t, file)
	})
	t.Run("section containing unreadable artwork", func(t *testing.T) {
		decode(
			t,
			io.NewSectionReader(
				unreadableMP3Artwork{
					bytes.NewReader(data),
					int64(len(tag)),
				},
				0,
				int64(len(data)),
			),
		)
	})
	t.Run("sequential source reads the leading tag", func(t *testing.T) {
		sequential := struct{ io.Reader }{bytes.NewReader(data)}
		decode(t, sequential)
	})
}

func countTestBlocks[T audio.Sample](decoder audio.Decoder[T]) (total int, err error) {
	defer func() { err = errors.Join(err, decoder.Close()) }()
	for {
		block, err := decoder.NextBlock()
		total += block.Frames()
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

type unreadableMP3Artwork struct {
	io.ReaderAt
	tagEnd int64
}

func (source unreadableMP3Artwork) ReadAt(p []byte, offset int64) (int, error) {
	const availableTagPrefix = 4 << 10
	if offset < source.tagEnd && offset+int64(len(p)) > availableTagPrefix {
		return 0, errors.New("artwork read")
	}
	return source.ReaderAt.ReadAt(p, offset)
}

func TestCodecOpenDecodesAACInMP4(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if block, err := decoder.NextBlock(); err != nil || block.Frames() == 0 {
		t.Fatalf("AAC in MP4 produced %d frames with %v", block.Frames(), err)
	}
}

func TestCodecOpenRecognizesWAVEFromAReader(t *testing.T) {
	data := pcmTestWAVE([][]int32{{8192, 24576}}, 16)
	d, err := audio.NewDecoder[int32](
		t.Context(),
		struct{ io.Reader }{bytes.NewReader(data)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if channels, depth := len(d.PCMFormat().Layout), d.PCMFormat().Encoding.Bits; channels != 1 || depth != 16 {
		t.Fatalf("decoded format = %d channels at %d bits, want mono at 16 bits", channels, depth)
	}
	if frames, err := countTestBlocks(d); err != nil || frames != (len(data)-44)/2 {
		t.Fatalf("decoded %d frames with error %v, want %d frames", frames, err, (len(data)-44)/2)
	}
}

func TestCodecOpenReportsUnknownAndTruncatedSignatures(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		want         error
	}{
		{
			"unknown",
			"RIFF",
			audio.ErrUnsupportedFormat,
		},
		{
			"truncated",
			"fLa",
			io.ErrUnexpectedEOF,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBufferString(tc.header))
			if decoder != nil || !errors.Is(err, tc.want) {
				t.Fatalf("codec.Open = %v, %v, want nil, %v", decoder, err, tc.want)
			}
		})
	}
}

func TestCodecOpenStopsWhenAStreamMakesNoProgress(t *testing.T) {
	decoder, err := audio.NewDecoder[int32](t.Context(), emptyFLACReads{})
	if decoder != nil || !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("codec.Open = %v, %v, want nil, %v", decoder, err, io.ErrNoProgress)
	}
}

type emptyFLACReads struct{}

func (emptyFLACReads) Read([]byte) (int, error) { return 0, nil }
