package opus_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/opus"
)

func TestDecoderPreservesTonesAndFrameCountsInAllOpusModes(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		preSkip int64
		layout  audio.Layout
		peaks   [][2]float64 // FFmpeg's decoded amplitude at 500 Hz and 900 Hz.
	}{
		{
			"silk",
			312,
			audio.Layout{audio.Mono},
			[][2]float64{{0.397, 0.001}},
		},
		{
			"celt",
			120,
			audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			[][2]float64{{0.401, 0}, {0, 0.198}},
		},
		{
			"hybrid",
			312,
			audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			[][2]float64{{0.145, 0.117}, {0.059, 0.158}},
		},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			head, packets := fixture(t, tc.mode)
			decoder, err := opus.NewDecoder(head)
			if err != nil {
				t.Fatal(err)
			}
			format := audio.Format{
				RateHz: 48000,
				Layout: tc.layout,
				Encoding: audio.Encoding{
					Kind: audio.FloatPCM,
					Bits: 32,
				},
			}
			if got := decoder.PCMFormat(); !got.Equal(format) || decoder.PreSkip() != tc.preSkip {
				t.Fatalf(
					"format = %+v, pre-skip = %d, want %+v with pre-skip %d",
					got,
					decoder.PreSkip(),
					format,
					tc.preSkip,
				)
			}
			samples := make([][]float32, len(tc.layout))
			for i, packet := range packets {
				block, err := decoder.Decode(packet)
				if err != nil || block.Frames() != 960 || len(block) != len(samples) {
					t.Fatalf("packet %d returned %d frames, %d channels, %v", i, block.Frames(), len(block), err)
				}
				for channel, plane := range block {
					samples[channel] = append(samples[channel], plane...)
				}
			}
			for channel, plane := range samples {
				for i, frequency := range []float64{500, 900} {
					amplitude := toneAmplitude(plane[3840:], frequency)
					if !(math.Abs(amplitude-tc.peaks[channel][i]) <= 0.03) {
						t.Fatalf(
							"channel %d amplitude at %g Hz = %.3f, FFmpeg = %.3f",
							channel,
							frequency,
							amplitude,
							tc.peaks[channel][i],
						)
					}
				}
			}
		})
	}
}

func TestDecoderAppliesOpusHeadGainAndSingleStreamChannelMapping(t *testing.T) {
	head, packets := fixture(t, "celt")
	original, err := opus.NewDecoder(head)
	if err != nil {
		t.Fatal(err)
	}
	mappedHead := append(bytes.Clone(head), 1, 1, 1, 0)
	mappedHead[18] = 255
	gain := int16(-1541) // Approximately -6.02 dB in Q7.8.
	binary.LittleEndian.PutUint16(mappedHead[16:], uint16(gain))
	mapped, err := opus.NewDecoder(mappedHead)
	if err != nil {
		t.Fatal(err)
	}
	for _, packet := range packets[:3] {
		before, err := original.Decode(packet)
		if err != nil {
			t.Fatal(err)
		}
		after, err := mapped.Decode(packet)
		if err != nil {
			t.Fatal(err)
		}
		for channel, plane := range after {
			for i, sample := range plane {
				want := 0.5 * before[1-channel][i]
				if !(math.Abs(float64(sample-want)) <= 0.0001) {
					t.Fatalf("channel %d frame %d = %g, want half-scale opposite channel %g", channel, i, sample, want)
				}
			}
		}
	}
	mappedHead[19] = 2
	if _, err := opus.NewDecoder(mappedHead); !errors.Is(err, opus.ErrUnsupported) {
		t.Fatalf("two elementary streams returned %v, want unsupported format", err)
	}
	if block, err := mapped.Decode(nil); block.Frames() != 0 || !errors.Is(err, opus.ErrMalformed) {
		t.Fatalf("empty packet returned %d frames and %v, want malformed data", block.Frames(), err)
	}
}

func fixture(t *testing.T, name string) ([]byte, [][]byte) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".opuspack")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 19 {
		t.Fatal("missing fixture OpusHead")
	}
	head, data := data[:19], data[19:]
	var packets [][]byte
	for len(data) > 0 {
		if len(data) < 2 {
			t.Fatal("missing fixture packet length")
		}
		size := int(binary.BigEndian.Uint16(data))
		if size == 0 || size > len(data)-2 {
			t.Fatalf("invalid fixture packet size %d", size)
		}
		packets = append(packets, data[2:2+size])
		data = data[2+size:]
	}
	if len(packets) != 8 {
		t.Fatalf("fixture has %d packets, want eight", len(packets))
	}
	return head, packets
}

func toneAmplitude(samples []float32, frequency float64) float64 {
	var real, imaginary float64
	for i, sample := range samples {
		sine, cosine := math.Sincos(2 * math.Pi * frequency * float64(i) / 48000)
		real += float64(sample) * cosine
		imaginary += float64(sample) * sine
	}
	return 2 * math.Hypot(real, imaginary) / float64(len(samples))
}
