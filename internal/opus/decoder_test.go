package opus_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"slices"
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
	mappedHead[20] = 2
	if _, err := opus.NewDecoder(mappedHead); !errors.Is(err, opus.ErrMalformed) {
		t.Fatalf("more coupled streams than total streams returned %v, want malformed data", err)
	}
	if block, err := mapped.Decode(nil); block.Frames() != 0 || !errors.Is(err, opus.ErrMalformed) {
		t.Fatalf("empty packet returned %d frames and %v, want malformed data", block.Frames(), err)
	}
}

func TestDecoderMapsMultipleStreamsAndKeepsPacketBoundaries(t *testing.T) {
	head, stereoPackets := fixture(t, "celt")
	monoHead, _ := fixture(t, "silk")
	mappedHead := append(bytes.Clone(head), 2, 1, 2, 1, 255, 2)
	mappedHead[9], mappedHead[18] = 4, 255
	a, b := stereoPackets[0][1:], stereoPackets[1][1:]
	if len(a) != len(b) || len(a) >= 252 || stereoPackets[0][0]&3 != 0 || stereoPackets[1][0]&3 != 0 {
		t.Fatal("fixture requires two equal-length frames with one-byte sizes")
	}
	toc := stereoPackets[0][0]
	body := append(bytes.Clone(a), b...)
	padded := append(bytes.Clone(body), make([]byte, 260)...)
	for _, tc := range []struct {
		name    string
		header  []byte
		lastLen byte
		pcm     []byte
	}{
		{name: "equal two-frame sizes", header: []byte{toc | 1}, lastLen: byte(len(a)), pcm: body},
		{name: "explicit two-frame sizes", header: []byte{toc | 2, byte(len(a))}, lastLen: byte(len(b)), pcm: body},
		{name: "VBR with trailing padding", header: []byte{toc | 3, 0xc2, 255, 6, byte(len(a))}, lastLen: byte(len(b)), pcm: padded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped, err := opus.NewDecoder(mappedHead)
			if err != nil {
				t.Fatal(err)
			}
			wantLayout := audio.Layout{"channel-1", "channel-2", "channel-3", "channel-4"}
			if got := mapped.PCMFormat().Layout; !slices.Equal(got, wantLayout) {
				t.Fatalf("discrete layout = %v, want %v", got, wantLayout)
			}
			stereo, err := opus.NewDecoder(head)
			if err != nil {
				t.Fatal(err)
			}
			mono, err := opus.NewDecoder(monoHead)
			if err != nil {
				t.Fatal(err)
			}
			// An uncoupled decoder outputs mono even when the TOC is stereo.
			monoPacket := append([]byte{toc | 1}, body...)
			payload := append(bytes.Clone(tc.header), tc.lastLen)
			payload = append(payload, tc.pcm...)
			block, err := mapped.Decode(append(bytes.Clone(payload), monoPacket...))
			if err != nil || block.Frames() != 1920 || len(block) != 4 {
				t.Fatalf("decoded %d frames and %d channels, error %v", block.Frames(), len(block), err)
			}
			stereoWant, err := stereo.Decode(append(bytes.Clone(tc.header), tc.pcm...))
			if err != nil {
				t.Fatal(err)
			}
			monoWant, err := mono.Decode(monoPacket)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(block[0], monoWant[0]) || !slices.Equal(block[1], stereoWant[1]) ||
				!slices.Equal(block[3], monoWant[0]) {
				t.Fatal("coupled or duplicated mono channel differs from elementary decode")
			}
			for _, sample := range block[2] {
				if sample != 0 {
					t.Fatal("silent channel contains decoded audio")
				}
			}
			if out, err := mapped.Decode(append(bytes.Clone(payload), stereoPackets[0]...)); out.Frames() != 0 || !errors.Is(err, opus.ErrMalformed) {
				t.Fatalf("unequal stream durations returned %d frames and %v", out.Frames(), err)
			}
			if out, err := mapped.Decode(append(bytes.Clone(payload), monoPacket...)); out.Frames() != 0 || !errors.Is(err, opus.ErrMalformed) {
				t.Fatalf("terminal decoder returned %d frames and %v", out.Frames(), err)
			}
		})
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
