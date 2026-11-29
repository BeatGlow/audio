package codec_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestWebMOpusPreservesSurroundSpeakersAndTrimsDelay(t *testing.T) {
	for _, tc := range []struct {
		file   string
		layout audio.Layout
	}{
		{file: "opus-5-1", layout: audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight,
			audio.BackLeft, audio.BackRight, audio.Subwoofer}},
		{file: "opus-7-1", layout: audio.Layout{audio.FrontLeft, audio.FrontCenter, audio.FrontRight,
			audio.SideLeft, audio.SideRight, audio.BackLeft, audio.BackRight, audio.Subwoofer}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile("../testdata/" + tc.file + ".webm")
			if err != nil {
				t.Fatal(err)
			}
			reference, err := os.ReadFile("../testdata/" + tc.file + ".f32le")
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			reader := bytes.NewReader(data)
			if got := codec.ReadSourceFormat(reader); got != (codec.SourceFormat{Codec: "Opus", SampleRateHz: 48000}) {
				t.Fatalf("source format = %+v", got)
			}
			decoder, err := audio.NewDecoder[float32](ctx, reader)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			format := decoder.PCMFormat()
			if format.RateHz != 48000 || !slices.Equal(format.Layout, tc.layout) ||
				format.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
				t.Fatalf("PCM format = %+v, want 48 kHz Float32 with %v", format, tc.layout)
			}
			checkWebMOpusPCM(t, decoder, tc.layout, reference)
			peaks, err := waveform.WaveForm(ctx, reader, reader.Size(), waveform.Options{Points: 16})
			if err != nil || len(peaks) != 16 || peaks[0][0] <= 0 || peaks[0][1] <= 0 {
				t.Fatalf("waveform = %v, error %v, want 16 audible stereo peaks", peaks, err)
			}
		})
	}
}

func checkWebMOpusPCM(t *testing.T, decoder audio.Decoder[float32], layout audio.Layout, reference []byte) {
	t.Helper()
	const wantFrames = 11520
	const referenceStep = 113
	frame := 0
	for {
		block, err := decoder.NextBlock()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if block.Channels() != len(layout) || frame+block.Frames() > wantFrames {
			t.Fatalf("unexpected block with %d channels and %d frames at frame %d", block.Channels(), block.Frames(), frame)
		}
		for i := range block.Frames() {
			if frame%referenceStep == 0 {
				for ch, speaker := range layout {
					if len(reference) < 4 {
						t.Fatal("PCM reference is incomplete")
					}
					want := math.Float32frombits(binary.LittleEndian.Uint32(reference))
					reference = reference[4:]
					got := block[ch][i]
					if !(math.Abs(float64(got-want)) <= 0.0001) {
						t.Fatalf("%s at frame %d = %.7f, libopus = %.7f", speaker, frame, got, want)
					}
				}
			}
			frame++
		}
	}
	if frame != wantFrames || len(reference) != 0 {
		t.Fatalf("decoded %d trimmed frames with %d reference bytes left, want %d frames", frame, len(reference), wantFrames)
	}
}
