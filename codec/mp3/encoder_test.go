package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/mp3"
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

			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(stream))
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

func TestMPEG1SpectrumEncoderWritesTableSevenPair(t *testing.T) {
	encoder, err := mp3.NewMPEG1SpectrumEncoder(48_000, 1, 128)
	if err != nil {
		t.Fatal(err)
	}
	var spectrum [2][2]mp3.MPEG1LongSpectrum
	spectrum[0][0][0] = float32(math.Pow(4, 4.0/3))
	spectrum[0][0][1] = -1
	data, err := encoder.AppendFrame(nil, &spectrum)
	if err != nil {
		t.Fatal(err)
	}
	var parser mp3.MPEG1FrameParser
	frame, err := parser.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	// ISO/IEC 11172-3 table B.7 encodes (4, 1) as 0000110. The
	// appended sign bits are 01 because the second coefficient is negative.
	if frame.MainDataBits != 9 || !bytes.Equal(frame.MainData, []byte{0x0c, 0x80}) {
		t.Fatalf("main data = %08b (%d bits), want 000011001", frame.MainData, frame.MainDataBits)
	}
}
