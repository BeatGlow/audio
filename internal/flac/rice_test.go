package flac

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/icza/bitio"

	flacheader "github.com/BeatGlow/audio/codec/flac/header"
)

func TestDecodeRiceFrameAcrossBufferRefills(t *testing.T) {
	samples := slices.Repeat([]int32{0, -1, 12345678, math.MaxInt32, math.MinInt32}, 8)
	tests := []struct {
		name      string
		oversized bool
		parameter uint8
		badCRC    bool
		truncated bool
		wantError error
	}{
		{name: "signed 32-bit samples", parameter: 30},
		{name: "one-word Rice symbols", parameter: 24},
		{name: "oversized residual", parameter: 30, oversized: true, wantError: ErrSampleOutOfRange},
		{name: "crc takes precedence", parameter: 30, oversized: true, badCRC: true, wantError: ErrCRCMismatch},
		{name: "partial frame", parameter: 30, truncated: true, wantError: io.ErrUnexpectedEOF},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expected := samples
			if test.parameter == 24 {
				// Five zero values align the first 64-bit symbol on a
				// byte boundary. A quotient of 39 takes 40 unary bits.
				expected = append(make([]int32, 5), slices.Repeat([]int32{39 << 23, -(39 << 23) - 1}, 18)...)
			}
			data := riceFrame(t, expected, test.parameter, test.oversized)
			if test.badCRC {
				data[len(data)-1] ^= 1
			}
			if test.truncated {
				data = data[:len(data)/2]
			}

			var frame Frame
			input := NewReaderSize(bytes.NewReader(data), 16)
			err := Decode(input, flacheader.StreamInfo{SampleRate: 44100, Channels: 1, BitDepth: 32}, &frame)
			if !errors.Is(err, test.wantError) {
				t.Fatalf("Decode error = %v, want %v", err, test.wantError)
			}
			if err == nil && (len(frame.Channels) != 1 || !slices.Equal(frame.Channels[0], expected)) {
				t.Fatalf("decoded samples = %v, want %v", frame.Channels, expected)
			}
		})
	}
}

func riceFrame(t *testing.T, samples []int32, k uint8, oversized bool) []byte {
	t.Helper()
	// Fixed blocking, explicit block length, 44.1 kHz, mono, 32-bit samples.
	header := []byte{0xff, 0xf8, 0x69, 0x0e, 0, byte(len(samples) - 1)}
	var crc8 uint8
	for _, b := range header {
		crc8 = Update8(crc8, b)
	}
	output := bytes.NewBuffer(append(header, crc8))
	wire := bitio.NewWriter(output)
	wire.TryWriteByte(0x10) // Fixed predictor of order zero.
	wire.TryWriteBits(1, 2) // Five-bit Rice parameters.
	wire.TryWriteBits(0, 4) // One partition.
	wire.TryWriteBits(uint64(k), 5)
	for i, sample := range samples {
		folded := uint64(uint32(sample<<1 ^ sample>>31))
		if oversized && i == 5 {
			folded = uint64(76) << k // Unary quotient longer than one word.
		}
		zeros := folded >> k
		for zeros >= 64 {
			wire.TryWriteBits(0, 64)
			zeros -= 64
		}
		wire.TryWriteBits(1, uint8(zeros)+1)
		wire.TryWriteBits(folded&((1<<k)-1), k)
	}
	if wire.TryError != nil {
		t.Fatal(wire.TryError)
	}
	if _, err := wire.Align(); err != nil {
		t.Fatal(err)
	}
	var crc16 uint16
	for _, b := range output.Bytes() {
		crc16 = Update16(crc16, b)
	}
	return binary.BigEndian.AppendUint16(output.Bytes(), crc16)
}
