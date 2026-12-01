package dolby_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/header"
	"github.com/BeatGlow/audio/internal/dolby"
)

func TestDecoderPreservesSpeakerPlanes(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		enhanced bool
		channels audio.Layout
		tones    []float64
	}{
		{
			name:     "AC-3 with distinct tones in each speaker",
			filename: "tones-5.1.ac3",
			channels: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
			},
			tones: []float64{300, 500, 700, 90, 1100, 1300},
		},
		{
			name:     "AC-3 with a single discrete surround speaker",
			filename: "tones-4.0.ac3",
			channels: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.BackCenter,
			},
			tones: []float64{300, 500, 700, 1000},
		},
		{
			name:     "Dolby Digital Plus mono",
			filename: "tone-mono.eac3",
			enhanced: true,
			channels: audio.Layout{audio.Mono},
			tones:    []float64{600},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet, err := os.ReadFile("testdata/" + tt.filename)
			if err != nil {
				t.Fatal(err)
			}
			d, err := dolby.NewDecoder(packet, tt.enhanced)
			if err != nil {
				t.Fatal(err)
			}
			format := d.PCMFormat()
			wantEncoding := audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			}
			if format.RateHz != 48000 || format.Encoding != wantEncoding || !slices.Equal(format.Layout, tt.channels) {
				t.Fatalf("decoded format = %+v, want 48000 Hz float32 with %v", format, tt.channels)
			}

			block, err := d.Decode(packet)
			if err != nil {
				t.Fatal(err)
			}
			if got := block.Frames(); got != 3072 {
				t.Fatalf("decoded %d samples per speaker, want both syncframes (3072)", got)
			}
			for channel, tone := range tt.tones {
				// Discard the initial overlap before measuring the known source tone.
				plane := block[channel][512:]
				got := amplitude(plane, tone)
				if math.IsNaN(got) || got < 0.03 || got > 0.17 {
					t.Errorf("%s tone at %.0f Hz amplitude %.4f, want near 0.1", tt.channels[channel], tone, got)
				}
				for other, frequency := range tt.tones {
					if other != channel && amplitude(plane, frequency) > 0.02 {
						t.Errorf(
							"speaker %s contains the %.0f Hz tone for %s",
							tt.channels[channel],
							frequency,
							tt.channels[other],
						)
					}
				}
			}
		})
	}
}

func TestDecoderRejectsWholeDamagedPacket(t *testing.T) {
	stream, err := os.ReadFile("testdata/tone-mono.eac3")
	if err != nil {
		t.Fatal(err)
	}
	badCRC := bytes.Clone(stream)
	badCRC[len(badCRC)-1] ^= 1
	dependent := bytes.Clone(stream)
	dependent[len(dependent)/2+2] |= 0x40 // second syncframe is dependent
	tests := []struct {
		name   string
		packet []byte
		err    error
	}{
		{
			"truncated second syncframe",
			stream[:len(stream)-1],
			io.ErrUnexpectedEOF,
		},
		{
			"corrupt second syncframe",
			badCRC,
			header.ErrFormat,
		},
		{
			"dependent channel data",
			dependent,
			header.ErrUnsupported,
		},
		{
			"excessive syncframe count",
			bytes.Repeat(stream, 33),
			header.ErrUnsupported,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := dolby.NewDecoder(stream, true)
			if err != nil {
				t.Fatal(err)
			}
			block, err := d.Decode(tt.packet)
			if !errors.Is(err, tt.err) || block.Frames() != 0 {
				t.Fatalf("decode returned %d frames and %v, want no PCM and %v", block.Frames(), err, tt.err)
			}
			if block, err := d.Decode(stream); !errors.Is(err, tt.err) || block.Frames() != 0 {
				t.Fatalf("read after terminal error returned %d frames and %v", block.Frames(), err)
			}
		})
	}
}

func amplitude(samples []float32, frequency float64) float64 {
	const rate = 48000
	var real, imaginary float64
	for i, sample := range samples {
		phase := 2 * math.Pi * frequency * float64(i) / rate
		sin, cos := math.Sincos(phase)
		real += float64(sample) * cos
		imaginary += float64(sample) * sin
	}
	return 2 * math.Hypot(real, imaginary) / float64(len(samples))
}
