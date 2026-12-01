package dolby_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/header"
	"github.com/BeatGlow/audio/internal/dolby"
)

func TestEAC3DependentSubstreamPreservesSevenPointOne(t *testing.T) {
	layout := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
		audio.FrontCenter,
		audio.Subwoofer,
		audio.BackLeft,
		audio.BackRight,
		audio.SideLeft,
		audio.SideRight,
	}
	wantFormat := audio.Format{
		RateHz: 48000,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	frequencies := [...]float64{733, 1009, 869, 79, 1499, 1637, 1223, 1357}
	for _, tc := range []struct {
		name        string
		packetBytes int
	}{
		{
			"replacement",
			4096,
		},
		{
			"additive",
			3072,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := readDolbyFixture(t, "tones-7.1-"+tc.name+".eac3")
			d, err := dolby.NewDecoder(input[:tc.packetBytes], true)
			if err != nil {
				t.Fatal(err)
			}
			if got := d.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}

			var collected [8][]float32
			packets := [][]byte{input[:tc.packetBytes], input[tc.packetBytes:]}
			for i, data := range packets {
				block, err := d.Decode(data)
				if err != nil || block.Frames() != (i+1)*1536 || len(block) != len(layout) {
					t.Fatalf("packet %d = %d frames, %d channels, %v", i, block.Frames(), len(block), err)
				}
				for ch, plane := range block {
					collected[ch] = append(collected[ch], plane...)
				}
			}
			for ch, plane := range collected {
				for tone, frequency := range frequencies {
					got := amplitude(plane[512:], frequency)
					if ch == tone && !(got > 0.12 && got < 0.24) || ch != tone && got > 0.03 {
						t.Errorf("%s at %.0f Hz has amplitude %.4f", layout[ch], frequency, got)
					}
				}
				for _, frequency := range []float64{3001, 3203} {
					if got := amplitude(plane[512:], frequency); got > 0.025 {
						t.Errorf("%s retained %.0f Hz compatibility tone at %.4f", layout[ch], frequency, got)
					}
				}
			}

			if tc.name == "replacement" {
				reference := readDolbyFixture(t, "tones-7.1-replacement.s16le")
				if wantBytes := len(collected[0]) * len(layout) * 2; len(reference) != wantBytes {
					t.Fatalf("reference has %d bytes, want %d", len(reference), wantBytes)
				}
				// The Rust reference reports L, C, R, Ls, Rs, LFE, Lrs, Rrs.
				referenceOrder := [...]int{0, 2, 1, 5, 6, 7, 3, 4}
				for ch, plane := range collected {
					var power, difference float64
					for i, sample := range plane {
						index := 2 * (i*len(layout) + referenceOrder[ch])
						want := float64(int16(binary.LittleEndian.Uint16(reference[index:]))) / 32768
						delta := float64(sample) - want
						power += want * want
						difference += delta * delta
					}
					if snr := 10 * math.Log10(power/difference); math.IsNaN(snr) || snr < 30 {
						t.Errorf("%s has %.2f dB SNR against independent PCM, want at least 30 dB", layout[ch], snr)
					}
				}
			}
		})
	}
}

func TestEAC3IncompleteProgramReturnsNoPCM(t *testing.T) {
	stream := readDolbyFixture(t, "tones-7.1-replacement.eac3")
	basePacket := stream[:4096]
	const independentBytes = 2292
	corrupt := bytes.Clone(stream)
	corrupt[len(corrupt)-1] ^= 1
	for _, tc := range []struct {
		name   string
		packet []byte
		want   error
	}{
		{
			"missing trailing dependent syncframe",
			stream[:2*4096+independentBytes],
			io.ErrUnexpectedEOF,
		},
		{
			"corrupt trailing dependent syncframe",
			corrupt,
			header.ErrFormat,
		},
		{
			"dependent syncframe without an independent syncframe",
			basePacket[independentBytes:],
			header.ErrUnsupported,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := dolby.NewDecoder(basePacket, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, packet := range [][]byte{tc.packet, basePacket} {
				block, err := d.Decode(packet)
				if !errors.Is(err, tc.want) || block.Frames() != 0 {
					t.Fatalf("decode returned %d frames and %v, want no PCM and %v", block.Frames(), err, tc.want)
				}
			}
		})
	}
}

func readDolbyFixture(t *testing.T, filename string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
