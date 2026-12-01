package truehd_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/truehd/header"
)

func TestParserIdentifiesNativePresentationInEveryAccessUnit(t *testing.T) {
	for _, tc := range []struct {
		fixture     string
		format      header.Format
		units       int
		restarts    int
		maxChannels [2]uint8
	}{
		{
			fixture: "48000-51.thd",
			format: header.Format{
				SampleRate:             48000,
				SamplesPerAccessUnit:   40,
				SubstreamCount:         2,
				SixChannelAssignment:   15,
				EightChannelAssignment: 15,
				PresentationMasks:      [4]uint8{1, 3, 3, 0},
			},
			units:       72,
			restarts:    5,
			maxChannels: [2]uint8{1, 5},
		},
		{
			fixture: "96000-stereo.thd",
			format: header.Format{
				SampleRate:             96000,
				SamplesPerAccessUnit:   80,
				SubstreamCount:         1,
				SixChannelAssignment:   1,
				EightChannelAssignment: 1,
				PresentationMasks:      [4]uint8{1, 1, 1, 0},
			},
			units:       26,
			restarts:    2,
			maxChannels: [2]uint8{1},
		},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data := fixture(t, tc.fixture)
			var parser header.Parser
			var restarts, units int
			for len(data) > 0 {
				frame := firstUnit(t, data)
				unit, err := parser.Parse(frame)
				if err != nil {
					t.Fatalf("access unit %d: %v", units, err)
				}
				if unit.Format != tc.format || len(unit.Auxiliary) != 0 {
					t.Fatalf(
						"access unit %d format = %+v, auxiliary bytes = %d",
						units,
						unit.Format,
						len(unit.Auxiliary),
					)
				}
				if unit.MajorSync {
					restarts++
				}
				for i, substream := range unit.Substreams[:unit.Format.SubstreamCount] {
					if !substream.HasChecksum || len(substream.Payload) == 0 || substream.HasRestart != unit.MajorSync {
						t.Fatalf("access unit %d substream %d lacks its protected payload or expected restart", units, i)
					}
					if substream.HasRestart && substream.Restart.MaxMatrixChannel != tc.maxChannels[i] {
						t.Fatalf(
							"access unit %d substream %d reaches matrix channel %d, want %d",
							units,
							i,
							substream.Restart.MaxMatrixChannel,
							tc.maxChannels[i],
						)
					}
				}
				units++
				data = data[len(frame):]
			}
			if units != tc.units || restarts != tc.restarts {
				t.Fatalf(
					"parsed %d access units and %d restarts, want %d and %d",
					units,
					restarts,
					tc.units,
					tc.restarts,
				)
			}
		})
	}
}

func TestParserRejectsCorruptUnitsBeforeUpdatingStreamFormat(t *testing.T) {
	stereo := fixture(t, "96000-stereo.thd")
	firstStereo := firstUnit(t, stereo)
	secondStereo := firstUnit(t, stereo[len(firstStereo):])
	firstSurround := firstUnit(t, fixture(t, "48000-51.thd"))
	// The 5.1 fixture has a 28-byte major sync and a two-entry directory.
	const firstDirectory = 32
	const firstSegment = 36
	const firstSegmentEnd = 152
	for _, tc := range []struct {
		name   string
		damage func([]byte) []byte
		want   error
	}{
		{
			"partial unit",
			func(data []byte) []byte { return data[:len(data)-1] },
			io.ErrUnexpectedEOF,
		},
		{
			"bytes beyond declared unit",
			func(data []byte) []byte { return append(data, 0, 0) },
			header.ErrMalformed,
		},
		{
			"zero length",
			func(data []byte) []byte { data[0], data[1] = 0, 0; return data },
			header.ErrMalformed,
		},
		{
			"oversized declaration",
			func(data []byte) []byte { data[0], data[1] = 0xff, 0xff; return data },
			io.ErrUnexpectedEOF,
		},
		{
			"FBB syntax",
			func(data []byte) []byte { data[7] = 0xbb; return data },
			header.ErrUnsupported,
		},
		{
			"major sync CRC",
			func(data []byte) []byte { data[30] ^= 1; return data },
			header.ErrMalformed,
		},
		{
			"directory parity",
			func(data []byte) []byte { data[firstDirectory] ^= 1; return data },
			header.ErrMalformed,
		},
		{
			"directory end beyond unit",
			func(data []byte) []byte {
				data[firstDirectory] ^= 1
				data[0] ^= 0x10 // Preserve nibble parity to exercise the bounds check.
				return data
			},
			header.ErrMalformed,
		},
		{
			"protected segment parity",
			func(data []byte) []byte { data[firstSegment] ^= 1; return data },
			header.ErrMalformed,
		},
		{
			"protected segment CRC",
			func(data []byte) []byte { data[firstSegmentEnd-1] ^= 1; return data },
			header.ErrMalformed,
		},
		{
			"restart header CRC",
			func(data []byte) []byte {
				data[firstSegment+16] ^= 0x80
				// Keep the outer checksum valid for this mutation.
				data[firstSegmentEnd-2] = 0x8a
				data[firstSegmentEnd-1] = 0x19
				return data
			},
			header.ErrMalformed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p header.Parser
			initial, err := p.Parse(firstStereo)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Parse(tc.damage(bytes.Clone(firstSurround))); !errors.Is(err, tc.want) {
				t.Fatalf("damaged access unit error = %v, want %v", err, tc.want)
			}
			next, err := p.Parse(secondStereo)
			if err != nil || next.Format != initial.Format {
				t.Fatalf(
					"following minor sync format = %+v, error = %v, want %+v",
					next.Format,
					err,
					initial.Format,
				)
			}
		})
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func firstUnit(t *testing.T, data []byte) []byte {
	t.Helper()
	n, err := header.AccessUnitSize(data)
	if err != nil || n > len(data) {
		t.Fatalf("access unit size = %d, error = %v, bytes left = %d", n, err, len(data))
	}
	return data[:n]
}
