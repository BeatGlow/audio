package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/mp3"
	_ "github.com/BeatGlow/audio/media/container/mp3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
)

func TestMPEG1PCMEncoderKeepsAudioThroughFinalPartialFrame(t *testing.T) {
	const (
		frameSize = 1152
		delay     = 1057
		frames    = 4*frameSize + 137
	)
	for _, tc := range []struct {
		name     string
		rate     int
		channels int
	}{
		{"44.1 kHz stereo", 44100, 2},
		{"48 kHz mono", 48000, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := make(audio.Buffer[float32], tc.channels)
			for ch := range pcm {
				pcm[ch] = make([]float32, frames)
			}
			// Start the tone within the final complete frame and stop
			// inside the partial frame, where its decoded samples depend
			// on flushing the analysis history.
			for i := 3 * frameSize; i < frames; i++ {
				pcm[0][i] = float32(0.45 * math.Sin(2*math.Pi*440*float64(i)/float64(tc.rate)))
			}

			var destination bytes.Buffer
			encoder, err := mp3.NewMPEG1PCMEncoder(&destination, tc.rate, tc.channels, 320)
			if err != nil {
				t.Fatal(err)
			}
			for start := 0; start < frames; {
				stop := min(start+301, frames)
				var batch [2][]float32
				for ch := range pcm {
					batch[ch] = pcm[ch][start:stop]
				}
				if n, err := encoder.WriteFrames(batch[:tc.channels]); n != stop-start || err != nil {
					t.Fatalf("accepted %d of %d frames: %v", n, stop-start, err)
				}
				start = stop
			}
			if err := encoder.Finish(); err != nil {
				t.Fatal(err)
			}

			decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(destination.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := decoder.Close(); err != nil {
					t.Error(err)
				}
			})
			format := decoder.PCMFormat()
			if format.RateHz != tc.rate || len(format.Layout) != tc.channels {
				t.Fatalf("decoded format = %+v, want %d Hz and %d channels", format, tc.rate, tc.channels)
			}
			var left []float32
			for {
				block, err := decoder.NextBlock()
				if len(block) != 0 {
					left = append(left, block[0]...)
					if tc.channels == 2 {
						for _, value := range block[1] {
							if value != 0 {
								t.Fatalf("silent right plane decoded as %g", value)
							}
						}
					}
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(left) != 6*frameSize {
				t.Fatalf("decoded %d samples, want %d", len(left), 6*frameSize)
			}
			// Compare only the last part of the source, since this is
			// where dropping the drain frame loses audible data.
			var errorPower, signalPower float64
			for i := frames - 300; i < frames; i++ {
				value := float64(pcm[0][i])
				delta := float64(left[i+delay]) - value
				errorPower += delta * delta
				signalPower += value * value
			}
			if errorRatio := math.Sqrt(errorPower / signalPower); !(errorRatio < 0.25) {
				t.Fatalf("delayed tone's normalized RMS error = %g, want < 0.25", errorRatio)
			}
		})
	}
}

func TestMPEG1PCMEncoderReportsShortOutputWrite(t *testing.T) {
	encoder, err := mp3.NewMPEG1PCMEncoder(shortMP3Writer{}, 48_000, 1, 128)
	if err != nil {
		t.Fatal(err)
	}
	// A malformed call must consume no input or output capacity, allowing
	// the caller to retry with corrected samples.
	invalid := audio.Buffer[float32]{{float32(math.NaN())}}
	if n, err := encoder.WriteFrames(invalid); n != 0 || !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("invalid sample wrote %d and returned %v", n, err)
	}
	pcm := audio.Buffer[float32]{make([]float32, 1152)}
	if n, err := encoder.WriteFrames(pcm); n != len(pcm[0]) || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short destination write accepted %d and returned %v", n, err)
	}
	if err := encoder.Finish(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("finish after short destination = %v", err)
	}
}

type shortMP3Writer struct{}

func (shortMP3Writer) Write(data []byte) (int, error) {
	return len(data) - 1, nil
}
