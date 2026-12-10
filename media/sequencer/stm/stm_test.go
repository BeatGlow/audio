package stm_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/stm"
)

func moduleFixture(minor uint8) []byte {
	orderCount := 128
	if minor == 0 {
		orderCount = 64
	}
	patternStart := 48 + 31*32 + orderCount
	pattern := []byte{0x30, 9, 0x81, 0x42, 0xfd, 0xfb}
	for range 253 {
		pattern = append(pattern, 0xfc)
	}
	sampleStart := (patternStart + len(pattern) + 15) &^ 15
	data := make([]byte, sampleStart+4)
	copy(data, "Fixture")
	copy(data[20:], "!Scream!")
	copy(data[28:], []byte{26, 2, 2, minor, 0x43, 1, 48})
	copy(data[48:], "sample")
	binary.LittleEndian.PutUint16(data[62:], uint16(sampleStart/16))
	binary.LittleEndian.PutUint16(data[64:], 4)
	binary.LittleEndian.PutUint16(data[66:], 1)
	binary.LittleEndian.PutUint16(data[68:], 4)
	data[70] = 32
	binary.LittleEndian.PutUint16(data[72:], 8448)
	data[1041] = 99
	copy(data[patternStart:], pattern)
	copy(data[sampleStart:], []byte{0x80, 0xff, 0, 0x7f})
	return data
}

func TestParseVersionedSTMLayout(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		minor, initialTempo, commandTempo, volume uint8
	}{
		{
			"2.00 compact orders and decimal tempo",
			0,
			0x67,
			0x66,
			64,
		},
		{
			"2.10 expanded orders and decimal tempo",
			10,
			0x67,
			0x66,
			64,
		},
		{
			"2.20 decimal tempo and global volume",
			20,
			0x67,
			0x66,
			48,
		},
		{
			"2.21 nibble tempo and global volume",
			21,
			0x43,
			0x42,
			48,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := moduleFixture(tc.minor)
			m, err := stm.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if m.Tempo != tc.initialTempo || m.GlobalVolume != tc.volume || !slices.Equal(m.Orders, []uint8{0}) {
				t.Fatalf("tempo, gain and orders = %02x, %d, %v", m.Tempo, m.GlobalVolume, m.Orders)
			}
			cells := m.Patterns[0][0]
			if cells[0] != (stm.Cell{
				Note:       0x30,
				Instrument: 1,
				Volume:     65,
				Command:    1,
				Param:      tc.commandTempo,
			}) ||
				cells[1] != (stm.Cell{
					Note:   254,
					Volume: 65,
				}) || cells[2] != (stm.Cell{}) ||
				cells[3] != (stm.Cell{
					Note:   255,
					Volume: 65,
				}) {
				t.Errorf("decoded first row = %+v", cells)
			}
			s := m.Samples[0]
			if s.LoopStart != 1 || s.LoopEnd != 4 || s.Rate != 8448 || !slices.Equal(s.PCM, []int8{-128, -1, 0, 127}) {
				t.Errorf("sample metadata and PCM = %+v", s)
			}
		})
	}
}

func TestParseRejectsTruncatedPCMAndInteriorMissingOrder(t *testing.T) {
	raw := moduleFixture(21)
	if _, err := stm.Parse(raw[:len(raw)-1]); err == nil {
		t.Error("accepted truncated sample data")
	}
	raw[1041], raw[1042], raw[1043] = 1, 0, 99
	if _, err := stm.Parse(raw); err == nil {
		t.Error("accepted missing pattern inside the order list")
	}
	for _, end := range []byte{98, 99, 255} {
		raw[1042] = end
		m, err := stm.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.Orders, []uint8{0}) {
			t.Errorf("first pass with marker %d = %v, want [0]", end, m.Orders)
		}
	}
}
