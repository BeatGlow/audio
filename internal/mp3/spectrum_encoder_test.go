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

func TestMPEG1SpectrumFramesPlayAtDeclaredRate(t *testing.T) {
	const bitrateKbps = 128
	const frames = 8
	for _, test := range []struct {
		name     string
		rate     int
		channels int
	}{
		{"44.1 kHz mono with padding", 44100, 1},
		{"48 kHz stereo with silent right channel", 48000, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoder, err := mp3.NewMPEG1SpectrumEncoder(test.rate, test.channels, bitrateKbps)
			if err != nil {
				t.Fatal(err)
			}
			var spectrum [2][2]mp3.MPEG1LongSpectrum
			for gr := range spectrum {
				spectrum[gr][0][3] = 0.05
				spectrum[gr][0][10] = -0.02
				spectrum[gr][0][11] = 0.01
			}
			var stream []byte
			for range frames {
				stream, err = encoder.AppendFrame(stream, &spectrum)
				if err != nil {
					t.Fatal(err)
				}
			}
			wantBytes := frames * 144_000 * bitrateKbps / test.rate
			if len(stream) != wantBytes {
				t.Fatalf("CBR stream has %d bytes, want %d", len(stream), wantBytes)
			}

			decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(stream))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := decoder.Close(); err != nil {
					t.Error(err)
				}
			})
			format := decoder.PCMFormat()
			if format.RateHz != test.rate || len(format.Layout) != test.channels {
				t.Fatalf("decoded format = %+v, want %d Hz and %d channels", format, test.rate, test.channels)
			}

			var decoded int
			var peak float64
			for {
				block, err := decoder.NextBlock()
				if len(block) != 0 {
					decoded += len(block[0])
					for _, value := range block[0] {
						peak = max(peak, math.Abs(float64(value)))
					}
					if test.channels == 2 {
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
			if decoded != frames*1152 || !(peak > 1e-3 && peak < 1) {
				t.Fatalf("decoded %d samples at peak %g, want %d finite non-silent samples without clipping", decoded, peak, frames*1152)
			}
		})
	}
}

func TestMPEG1SpectrumEncoderCanRetryInvalidInput(t *testing.T) {
	newEncoder := func() *mp3.MPEG1SpectrumEncoder {
		t.Helper()
		encoder, err := mp3.NewMPEG1SpectrumEncoder(44100, 1, 128)
		if err != nil {
			t.Fatal(err)
		}
		return encoder
	}
	encoder := newEncoder()
	var spectrum [2][2]mp3.MPEG1LongSpectrum
	spectrum[0][0][0] = float32(math.Inf(1))
	prefix := []byte("prefix")
	got, err := encoder.AppendFrame(bytes.Clone(prefix), &spectrum)
	if !errors.Is(err, audio.ErrFormat) || !bytes.Equal(got, prefix) {
		t.Fatalf("invalid input changed output or returned wrong error: output %q, error %v", got, err)
	}
	spectrum[0][0][0] = 0.1

	got, err = encoder.AppendFrame(got, &spectrum)
	if err != nil {
		t.Fatal(err)
	}
	want, err := newEncoder().AppendFrame(bytes.Clone(prefix), &spectrum)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("retry produced different audio bytes from a fresh encoder")
	}
}

func TestMPEG1SpectrumEncoderPreservesSignedPairWithAdaptiveBooks(t *testing.T) {
	const frames = 3
	const samplesPerFrame = 1152
	encoder, err := mp3.NewMPEG1SpectrumEncoder(48_000, 1, 128)
	if err != nil {
		t.Fatal(err)
	}
	var spectrum [2][2]mp3.MPEG1LongSpectrum
	spectrum[0][0][0] = float32(math.Pow(4, 4.0/3) / 32)
	spectrum[0][0][1] = -1.0 / 32
	var encoded []byte
	for range frames {
		encoded, err = encoder.AppendFrame(encoded, &spectrum)
		if err != nil {
			t.Fatal(err)
		}
	}

	// A reference frame uses gain 190 and Table B.7 book 7, where (4, 1)
	// is 0000110 followed by signs 01. Other books may code the same PCM.
	var reference [384]byte
	copy(reference[:], []byte{
		0xff, 0xfb, 0x94, 0xc0,
		0x00, 0x00, 0x00, 0x24, 0x03, 0x7c, 0x03, 0x9c, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x0c, 0x80,
	})
	decode := func(data []byte) []float32 {
		t.Helper()
		decoder, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = decoder.Close() }()
		samples := make([]float32, frames*samplesPerFrame+1)
		n, err := decoder.ReadFrames(audio.Buffer[float32]{samples})
		if n != frames*samplesPerFrame || !errors.Is(err, io.EOF) {
			t.Fatalf("decoded %d frames with %v", n, err)
		}
		return samples[:n]
	}
	want, actual := decode(bytes.Repeat(reference[:], frames)), decode(encoded)
	var signalPower, errorPower float64
	for i, value := range want {
		delta := float64(actual[i]) - float64(value)
		errorPower += delta * delta
		signalPower += float64(value) * float64(value)
	}
	if signalPower == 0 || !(errorPower < 1e-5*signalPower) {
		t.Fatalf("signed pair signal power = %g, error power = %g", signalPower, errorPower)
	}
}
