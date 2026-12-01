package codec_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"testing"

	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestOpusContainersPreserveThePresentedPCM(t *testing.T) {
	const wantFrames = 15216
	const referenceStep = 113
	reference := containerFixture(t, "opus-stereo.f32le")
	for _, tc := range []struct {
		file   string
		stream bool
	}{
		{file: "opus-stereo.opus", stream: true},
		{file: "opus-progressive.mp4"},
		{file: "opus-fragmented.mp4"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			raw := containerFixture(t, tc.file)
			reader := bytes.NewReader(raw)
			checkContainerIdentification(t, reader, opusstream.Identifier, 48000, "Opus tones")
			var input io.Reader = reader
			if tc.stream {
				input = bytes.NewBuffer(raw)
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if decoder.Metadata().Title() != "Opus tones" {
				t.Fatalf("decoder title = %q", decoder.Metadata().Title())
			}
			wantFormat := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
			if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			if _, canSeek := decoder.(audio.FrameSeeker); tc.stream && canSeek {
				t.Fatal("forward-only input exposed audio.FrameSeeker")
			}
			if counter, ok := decoder.(audio.FrameCounter); !tc.stream {
				if !ok {
					t.Fatal("missing MP4 frame count")
				}
				if n, known := counter.FrameCount(); !known || n != wantFrames {
					t.Fatalf("MP4 frame count = %d, known %t", n, known)
				}
			}
			frames, refOffset := 0, 0
			for {
				block, err := decoder.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				for i := range block.Frames() {
					if frames%referenceStep == 0 {
						for ch, plane := range block {
							if refOffset+4 > len(reference) {
								t.Fatal("extra Opus PCM")
							}
							want := math.Float32frombits(binary.LittleEndian.Uint32(reference[refOffset:]))
							refOffset += 4
							if !(math.Abs(float64(plane[i]-want)) < 0.0001) {
								t.Fatalf("channel %d frame %d = %f, libopus = %f", ch, frames, plane[i], want)
							}
						}
					}
					frames++
				}
			}
			if frames != wantFrames || refOffset != len(reference) {
				t.Fatalf("presented %d frames, want %d", frames, wantFrames)
			}
			checkContainerWaveform(t, reader)
		})
	}
}

func TestOggFLACPreserves24BitPCMOnForwardOnlyInput(t *testing.T) {
	raw := containerFixture(t, "flac-stereo-24.oga")
	reader := bytes.NewReader(raw)
	checkContainerIdentification(t, reader, flacstream.Identifier, 44100, "FLAC tones")
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(raw))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	wantFormat := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	if got := decoder.PCMFormat(); !got.Equal(wantFormat) || decoder.Metadata().Title() != "FLAC tones" {
		t.Fatalf("format = %+v and title %q", got, decoder.Metadata().Title())
	}
	var pcm []byte
	for {
		block, err := decoder.NextBlock()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := range block.Frames() {
			for _, plane := range block {
				pcm = binary.LittleEndian.AppendUint32(pcm, uint32(plane[i]))
			}
		}
	}
	const wantHash = "48daa4ff321c4d2911062d255e6fac87ae9a4790f4a961c9c355e582cea2beac"
	if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); got != wantHash {
		t.Fatalf("PCM hash for %d frames = %s, want %s", len(pcm)/8, got, wantHash)
	}
	checkContainerWaveform(t, reader)
}

func checkContainerIdentification(t *testing.T, reader *bytes.Reader, name string, rate int, title string) {
	t.Helper()
	if got := codec.ReadSourceFormat(reader); got != (codec.SourceFormat{Codec: name, SampleRateHz: rate}) {
		t.Fatalf("source format = %+v, want %s at %d Hz", got, name, rate)
	}
	tags, err := codec.ReadMetadata(t.Context(), reader, reader.Size())
	if err != nil || tags.Title() != title {
		t.Fatalf("file title = %q, error %v, want %q", tags.Title(), err, title)
	}
}

func checkContainerWaveform(t *testing.T, reader *bytes.Reader) {
	t.Helper()
	peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{Points: 16})
	if err != nil || len(peaks) != 16 || peaks[0][0] <= 0 || peaks[0][1] <= 0 {
		t.Fatalf("waveform = %v, error %v, want 16 audible stereo peaks", peaks, err)
	}
}

func containerFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
