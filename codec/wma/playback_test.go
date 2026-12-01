package wma_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/waveform"
)

func TestWMAPlaybackMatchesFFmpeg(t *testing.T) {
	for _, file := range []struct {
		name   string
		rate   int
		layout audio.Layout
		lead   int
	}{
		{name: "wma-standard-v1", rate: 22050, layout: audio.MonoLayout, lead: 1024},
		{name: "wma-standard-v2", rate: 44100, layout: audio.StereoLayout, lead: 2048},
		{name: "wma-standard-noise", rate: 16000, layout: audio.MonoLayout, lead: 512},
		{name: "wma-standard-reservoir", rate: 44100, layout: audio.StereoLayout, lead: 2048},
	} {
		t.Run(file.name, func(t *testing.T) {
			data := wmaFixture(t, file.name+".wma")
			wantCodec, wantRate := asf.Identifier, file.rate
			if gotCodec, gotRate := audio.ReadSourceFormat(bytes.NewBuffer(data)); gotCodec != wantCodec || gotRate != wantRate {
				t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantCodec, wantRate)
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			format := decoder.PCMFormat()
			if format.RateHz != file.rate || !slices.Equal(format.Layout, file.layout) {
				t.Fatalf("PCM format = %+v, want %d Hz and %v", format, file.rate, file.layout)
			}
			reference := wmaReference(t, file.name+".f32le.gz")
			compareWMA(t, decoder, reference, file.lead, len(file.layout))
		})
	}
}

func TestWMATagsAndWaveformFromFileOffset(t *testing.T) {
	data := wmaFixture(t, "wma-standard-v2.wma")
	prefix := []byte("bytes before the ASF header")
	input := bytes.NewReader(append(prefix, data...))
	start := int64(len(prefix))
	if _, err := input.Seek(start, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if gotCodec, gotRate := audio.ReadSourceFormat(input); gotCodec != asf.Identifier {
		t.Fatalf("source format at offset = %q at %d Hz", gotCodec, gotRate)
	}
	if offset, err := input.Seek(0, io.SeekCurrent); err != nil || offset != start {
		t.Fatalf("source position = %d, error %v, want %d", offset, err, start)
	}

	ctx := t.Context()
	file := io.NewSectionReader(input, start, int64(len(data)))
	metadata, err := audio.ReadMetadata(ctx, file, file.Size())
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewDecoder[float32](ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	for _, tags := range []tag.Metadata{metadata, decoder.Metadata()} {
		if tags.Title() != "WMA Stereo Tones" || tags.First(tag.Artists) != "BeatGlow" ||
			tags.First(tag.Album) != "WMA Fixtures" || tags.First(tag.TrackNumber) != "3" {
			t.Fatalf("ASF file tags = %+v", tags.SourceTags())
		}
	}
	if block, err := decoder.NextBlock(); err != nil || block.Frames() == 0 {
		t.Fatalf("decode at the ASF offset returned %d frames, error %v", block.Frames(), err)
	}

	peaks, err := waveform.WaveForm(ctx, file, file.Size(), waveform.Options{Points: 16})
	if err != nil || len(peaks) != 16 {
		t.Fatalf("waveform returned %d peaks, error %v", len(peaks), err)
	}
	if peak := peaks[8]; !(peak[0] > 0.25 && peak[1] > 0.15 && peak[0] > peak[1]) {
		t.Fatalf("waveform peak = %v, want the left tone louder than the right", peak)
	}
	if _, err := audio.NewDecoder[float32](ctx, bytes.NewBuffer(data)); !errors.Is(err, audio.ErrSeekRequired) {
		t.Fatalf("forward-only WMA input returned %v, want ErrSeekRequired", err)
	}
}

func wmaFixture(t *testing.T, filename string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func wmaReference(t *testing.T, filename string) []byte {
	t.Helper()
	gzipReader, err := gzip.NewReader(bytes.NewReader(wmaFixture(t, filename)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gzipReader.Close() })
	raw, err := io.ReadAll(gzipReader)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func compareWMA(t *testing.T, decoder audio.Decoder[float32], reference []byte, lead, channels int) {
	t.Helper()
	wantFrames := len(reference) / (4 * channels)
	frame := 0
	for {
		block, err := decoder.NextBlock()
		for i := range block.Frames() {
			if frame >= lead+wantFrames {
				t.Fatalf("unexpected decoded PCM at frame %d", frame)
			}
			if frame >= lead {
				for ch := range channels {
					offset := 4 * ((frame-lead)*channels + ch)
					want := math.Float32frombits(binary.LittleEndian.Uint32(reference[offset:]))
					if got := block[ch][i]; !(math.Abs(float64(got-want)) <= 2e-5) {
						t.Fatalf("frame %d channel %d = %g, want %g", frame, ch, got, want)
					}
				}
			}
			frame++
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if frames := lead + wantFrames; frame != frames {
		t.Fatalf("decoded %d frames, want %d", frame, frames)
	}
}

func TestWMAVariableASFPacketsAndPackedBlocks(t *testing.T) {
	decoder := openWMAFixture[float32](t, wmaFixture(t, "wma-standard-variable-asf.wma"))
	compareWMA(t, decoder, wmaReference(t, "wma-standard-v2.f32le.gz"), 2048, 2)
}

func TestWMABroadcastCaptureWithoutDataObjectLength(t *testing.T) {
	data := wmaFixture(t, "wma-standard-v2.wma")
	dataOffset := binary.LittleEndian.Uint64(data[16:])
	const filePropertiesFlags = 30 + 24 + 64
	binary.LittleEndian.PutUint32(data[filePropertiesFlags:], 1)
	binary.LittleEndian.PutUint64(data[dataOffset+16:], 0)
	decoder := openWMAFixture[float32](t, data)
	compareWMA(t, decoder, wmaReference(t, "wma-standard-v2.f32le.gz"), 2048, 2)
}
