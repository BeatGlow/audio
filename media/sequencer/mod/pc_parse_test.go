package mod_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestParsePCMODUsesEachSignatureWidthToFindNotesAndPCM(t *testing.T) {
	for _, test := range []struct {
		signature string
		channels  int
	}{
		{"1CHN", 1},
		{"4CHN", 4},
		{"6CHN", 6},
		{"8CHN", 8},
		{"9CHN", 9},
		{"10CH", 10},
		{"12CN", 12},
		{"32CH", 32},
		{"32CN", 32},
	} {
		t.Run(test.signature, func(t *testing.T) {
			data := pcMODPatternFixture(test.signature, test.channels)
			m, err := mod.Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.ChannelCount(); got != test.channels {
				t.Fatalf("channel count = %d, want %d", got, test.channels)
			}
			if len(m.Patterns) != 2 || m.SongLength != 1 {
				t.Fatalf("stored patterns = %d, playable orders = %d, want 2 and 1", len(m.Patterns), m.SongLength)
			}

			wantFirst := mod.Cell{Sample: 1, Period: 428}
			var legacyPattern [64][4]mod.Cell = m.Patterns[0]
			if got := legacyPattern[0][0]; got != wantFirst {
				t.Fatalf("four-channel Pattern API first note = %+v, want %+v", got, wantFirst)
			}
			if got, ok := m.PatternCell(0, 0, 0); !ok || got != wantFirst {
				t.Fatalf("first note = %+v, found %t, want %+v", got, ok, wantFirst)
			}

			wantLast := mod.Cell{Sample: 17, Period: 107, Effect: 8, Param: 255}
			if got, ok := m.PatternCell(1, 63, test.channels-1); !ok || got != wantLast {
				t.Fatalf("last channel of retained pattern = %+v, found %t, want %+v", got, ok, wantLast)
			}
			if got := m.Samples[0].PCM[0]; !slices.Equal(got, []float64{0.5, -0.5, 127.0 / 128, -1}) {
				t.Fatalf("PCM after retained pattern = %v", got)
			}

			for _, pos := range [][3]int{{-1, 0, 0}, {2, 0, 0}, {0, -1, 0}, {0, 64, 0}, {0, 0, -1}, {0, 0, test.channels}} {
				if got, ok := m.PatternCell(pos[0], pos[1], pos[2]); ok {
					t.Errorf("out-of-bounds cell %v was reported as %+v", pos, got)
				}
			}
		})
	}
}

func TestParsePCMODRejectsUnsupportedWidthsAndIncompleteAudio(t *testing.T) {
	const headerBytes, channels = 1084, 8
	for _, test := range []struct {
		name      string
		signature string
		length    int
	}{
		{"zero channels", "0CHN", -1},
		{"zero padded width", "08CH", -1},
		{"above supported width", "33CN", -1},
		{"invalid width digit", "1aCH", -1},
		{"truncated signature", "8CHN", headerBytes - 1},
		{"truncated channel data", "8CHN", headerBytes + 64*channels*4 - 1},
		{"truncated sample data", "8CHN", headerBytes + 64*channels*4 + 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := pcMODPatternFixture(test.signature, channels)
			if test.length >= 0 {
				data = data[:test.length]
			}
			if loaded, err := mod.Parse(data); err == nil {
				t.Fatalf("parsed invalid MOD as a %d-channel song", loaded.ChannelCount())
			}
		})
	}
}

func pcMODPatternFixture(signature string, channels int) []byte {
	const headerBytes, bytesPerCell = 1084, 4
	patternBytes := 64 * channels * bytesPerCell
	pcm := []byte{64, 192, 127, 128}
	pcmStart := headerBytes + 2*patternBytes
	data := make([]byte, pcmStart+len(pcm))
	data[950], data[951] = 1, 127
	data[953] = 1 // Only order zero plays, but both patterns are present.
	binary.BigEndian.PutUint16(data[42:44], uint16(len(pcm)/2))
	data[45] = 64
	copy(data[1080:headerBytes], signature)
	copy(data[headerBytes:], []byte{0x01, 0xac, 0x10, 0x00})
	copy(data[pcmStart-bytesPerCell:], []byte{0x10, 0x6b, 0x18, 0xff})
	copy(data[pcmStart:], pcm)
	return data
}
